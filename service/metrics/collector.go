package metrics

import (
	"context"
	"log"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"sealchat/model"
)

// Config 定义采样周期、保留时间等行为。
type Config struct {
	Interval  time.Duration
	Retention time.Duration
	OnlineTTL time.Duration
}

// Collector 负责汇聚实时指标并周期性写入数据库。
type Collector struct {
	cfg           Config
	connCount     atomic.Int64
	messageWindow atomic.Int64
	lastWindowEnd time.Time // 仅采样循环访问
	userStates    sync.Map  // string -> *userPresence
	latestSample  atomic.Pointer[model.ServiceMetricSample]
}

type userPresence struct {
	connections atomic.Int32
	lastActive  atomic.Int64
}

var (
	defaultCollector *Collector
	initOnce         sync.Once
)

// Init 创建全局采集器实例。
func Init(cfg Config) *Collector {
	initOnce.Do(func() {
		defaultCollector = newCollector(cfg)
	})
	return defaultCollector
}

// Get 返回全局采集器。
func Get() *Collector {
	return defaultCollector
}

func newCollector(cfg Config) *Collector {
	if cfg.Interval <= 0 {
		cfg.Interval = time.Minute
	}
	if cfg.Retention <= 0 {
		cfg.Retention = 7 * 24 * time.Hour
	}
	if cfg.OnlineTTL <= 0 {
		cfg.OnlineTTL = 2 * time.Minute
	}
	return &Collector{cfg: cfg}
}

// Start 仅同步读取最近快照，返回的通道在后台采样退出后关闭。
func (c *Collector) Start(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	if c == nil {
		close(done)
		return done
	}
	if ctx == nil {
		ctx = context.Background()
	}
	c.warmLatestFromDB()
	go func() {
		defer close(done)
		c.loop(ctx)
	}()
	return done
}

func (c *Collector) loop(ctx context.Context) {
	for ctx.Err() == nil {
		c.sampleOnce(ctx)
		// 从采样结束开始计时，慢查询恢复后不追赶错过的周期。
		select {
		case <-time.After(c.cfg.Interval):
		case <-ctx.Done():
			return
		}
	}
}

func (c *Collector) sampleOnce(ctx context.Context) {
	sample, err := c.buildSample(ctx)
	if err != nil {
		log.Printf("metrics: build sample failed: %v", err)
		return
	}
	err = model.InsertServiceMetricSample(sample)
	c.latestSample.Store(sample)
	if err != nil {
		if strings.Contains(err.Error(), "database is locked") {
			return
		}
		log.Printf("metrics: insert sample failed: %v", err)
	}
	cutoff := sample.TimestampMs - c.cfg.Retention.Milliseconds()
	if err := model.DeleteServiceMetricBefore(cutoff); err != nil {
		if strings.Contains(err.Error(), "database is locked") {
			return
		}
		log.Printf("metrics: cleanup expired samples failed: %v", err)
	}
}

func (c *Collector) warmLatestFromDB() {
	if c == nil {
		return
	}
	sample, err := model.GetLatestServiceMetricSample()
	if err != nil || sample == nil {
		return
	}
	c.latestSample.Store(sample)
}

func (c *Collector) buildSample(ctx context.Context) (*model.ServiceMetricSample, error) {
	now := time.Now()
	timestamp := now.UnixMilli()
	conn := c.connCount.Load()
	online := c.countOnlineUsers(timestamp)
	userTotal, err := model.CountActiveUsers()
	if err != nil {
		return nil, err
	}
	worldCount, err := model.CountWorlds()
	if err != nil {
		return nil, err
	}
	channelCount, err := model.CountChannels()
	if err != nil {
		return nil, err
	}
	privateChannelCount, err := model.CountPrivateChannels()
	if err != nil {
		return nil, err
	}
	messageStats, err := model.CountMessageStatusStats(ctx)
	if err != nil {
		return nil, err
	}
	attachmentStats, err := LoadAttachmentStatusStats(now)
	if err != nil {
		return nil, err
	}
	if messageStats == nil {
		messageStats = &model.MessageStatusStats{}
	}
	if attachmentStats == nil {
		attachmentStats = &model.AttachmentStatusStats{}
	}

	// 查询失败时保留窗口，下一次成功采样按实际间隔折算吞吐。
	end := time.Now()
	interval := c.cfg.Interval
	if !c.lastWindowEnd.IsZero() {
		interval = end.Sub(c.lastWindowEnd)
	}
	c.lastWindowEnd = end
	sample := &model.ServiceMetricSample{
		TimestampMs:           timestamp,
		ConcurrentConnections: conn,
		OnlineUsers:           online,
		MessagesPerMinute:     normalizeThroughput(c.messageWindow.Swap(0), interval),
		RegisteredUsers:       userTotal,
		WorldCount:            worldCount,
		ChannelCount:          channelCount,
		PrivateChannelCount:   privateChannelCount,
		MessageCount:          messageStats.TotalMessages,
		MessageCountIC:        messageStats.ICMessages,
		MessageCountOOC:       messageStats.OOCMessages,
		MessageCharCount:      messageStats.TotalChars,
		MessageCharCountIC:    messageStats.ICChars,
		MessageCharCountOOC:   messageStats.OOCChars,
		AttachmentCount:       attachmentStats.TotalCount,
		AttachmentBytes:       attachmentStats.TotalBytes,
		AttachmentImageCount:  attachmentStats.ImageCount,
		AttachmentImageBytes:  attachmentStats.ImageBytes,
		AttachmentFontCount:   attachmentStats.FontCount,
		AttachmentFontBytes:   attachmentStats.FontBytes,
	}
	return sample, nil
}

func normalizeThroughput(window int64, interval time.Duration) int64 {
	if window <= 0 {
		return 0
	}
	intervalSeconds := interval.Seconds()
	if intervalSeconds == 0 {
		return window
	}
	rate := float64(window) * 60 / intervalSeconds
	return int64(math.Round(rate))
}

func (c *Collector) countOnlineUsers(nowMs int64) int64 {
	cutoff := nowMs - c.cfg.OnlineTTL.Milliseconds()
	var total int64
	c.userStates.Range(func(key, value any) bool {
		presence, ok := value.(*userPresence)
		if !ok {
			return true
		}
		if presence.connections.Load() <= 0 {
			c.userStates.Delete(key)
			return true
		}
		if presence.lastActive.Load() >= cutoff {
			total++
		}
		return true
	})
	return total
}

// RecordConnectionOpened 在验证通过时调用。
func (c *Collector) RecordConnectionOpened(userID string) {
	if c == nil || userID == "" {
		return
	}
	c.connCount.Add(1)
	presence := c.ensurePresence(userID)
	presence.connections.Add(1)
	presence.lastActive.Store(time.Now().UnixMilli())
}

// RecordConnectionClosed 在连接关闭时调用。
func (c *Collector) RecordConnectionClosed(userID string) {
	if c == nil || userID == "" {
		return
	}
	if c.connCount.Add(-1) < 0 {
		c.connCount.Store(0)
	}
	if value, ok := c.userStates.Load(userID); ok {
		presence, _ := value.(*userPresence)
		if presence != nil {
			if presence.connections.Add(-1) <= 0 {
				c.userStates.Delete(userID)
			} else {
				presence.lastActive.Store(time.Now().UnixMilli())
			}
		}
	}
}

// RecordUserHeartbeat 在接收到 ping 或业务心跳时调用。
func (c *Collector) RecordUserHeartbeat(userID string) {
	if c == nil || userID == "" {
		return
	}
	presence := c.ensurePresence(userID)
	presence.lastActive.Store(time.Now().UnixMilli())
}

// RecordMessage 在消息写入成功时调用。
func (c *Collector) RecordMessage() {
	if c == nil {
		return
	}
	c.messageWindow.Add(1)
}

// LatestSample 返回最近一次采样结果。
func (c *Collector) LatestSample() (*model.ServiceMetricSample, bool) {
	if c == nil {
		return nil, false
	}
	ptr := c.latestSample.Load()
	if ptr == nil || ptr.TimestampMs == 0 {
		return nil, false
	}
	copy := *ptr
	return &copy, true
}

func (c *Collector) ensurePresence(userID string) *userPresence {
	value, ok := c.userStates.Load(userID)
	if ok {
		if presence, valid := value.(*userPresence); valid {
			return presence
		}
	}
	presence := &userPresence{}
	actual, _ := c.userStates.LoadOrStore(userID, presence)
	if result, ok := actual.(*userPresence); ok {
		return result
	}
	return presence
}

// Interval 返回采样周期。
func (c *Collector) Interval() time.Duration {
	if c == nil || c.cfg.Interval <= 0 {
		return time.Minute
	}
	return c.cfg.Interval
}

// Retention 返回保留时长。
func (c *Collector) Retention() time.Duration {
	if c == nil || c.cfg.Retention <= 0 {
		return 7 * 24 * time.Hour
	}
	return c.cfg.Retention
}

// CurrentConnectionCount 返回当前已认证连接数。
func (c *Collector) CurrentConnectionCount() int64 {
	if c == nil {
		return 0
	}
	return c.connCount.Load()
}

// OnlineTTL 返回在线判定窗口。
func (c *Collector) OnlineTTL() time.Duration {
	if c == nil || c.cfg.OnlineTTL <= 0 {
		return 2 * time.Minute
	}
	return c.cfg.OnlineTTL
}
