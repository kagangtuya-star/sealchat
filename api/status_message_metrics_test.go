package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"sealchat/model"
	"sealchat/service/metrics"
	"sealchat/utils"
)

func TestInputStatsSessionsCompatibility(t *testing.T) {
	initOneBotAPITestEnv(t)
	user := createOneBotTestUser(t, "stats-viewer", false, "")
	app := fiber.New()
	app.Get("/sessions", func(c *fiber.Ctx) error {
		c.Locals("user", user)
		return UserInputStatsSessions(c)
	})
	app.Get("/busy", func(c *fiber.Ctx) error {
		return respondStatsError(c, model.ErrStatsBusy)
	})
	request := func(path string) *http.Response {
		t.Helper()
		res, err := app.Test(httptest.NewRequest(http.MethodGet, path, nil))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { res.Body.Close() })
		return res
	}
	var legacy []model.InputStatsSessionMessage
	res := request("/sessions")
	if err := json.NewDecoder(res.Body).Decode(&legacy); err != nil || res.StatusCode != http.StatusOK || legacy == nil || len(legacy) != 0 {
		t.Fatal(res.StatusCode, legacy, err)
	}
	var bundle model.InputStatsSessionsResult
	res = request("/sessions?withOverview=true")
	if err := json.NewDecoder(res.Body).Decode(&bundle); err != nil || res.StatusCode != http.StatusOK || bundle.Messages == nil || bundle.Overview == nil || bundle.Overview.TotalMessages != 0 {
		t.Fatal(res.StatusCode, bundle, err)
	}
	if res = request("/busy"); res.StatusCode != http.StatusTooManyRequests || res.Header.Get("Retry-After") != "3" {
		t.Fatal(res.StatusCode, res.Header)
	}
}

func TestStatusWebhookMessageMetrics(t *testing.T) {
	initOneBotAPITestEnv(t)
	bot := createOneBotTestUser(t, "metrics-bot", true, "")
	_, channel := createOneBotTestWorldAndChannel(t, bot.ID)
	collector := metrics.Init(metrics.Config{Interval: time.Minute})
	integration := &model.ChannelWebhookIntegrationModel{StringPKBaseModel: model.StringPKBaseModel{ID: "metrics-" + utils.NewID()}}
	app := fiber.New()
	app.Post("/message", func(c *fiber.Ctx) error {
		content := "Webhook 消息统计"
		if c.Query("empty") == "true" {
			content = ""
		}
		return webhookMessageCreate(c, integration, bot, channel, &webhookWriteRequest{
			Message: &webhookMessagePayload{Content: content},
		})
	})
	for _, tc := range []struct {
		url    string
		status int
	}{
		{"/message", http.StatusOK},
		{"/message?empty=true", http.StatusBadRequest},
	} {
		response, err := app.Test(httptest.NewRequest(http.MethodPost, tc.url, nil), -1)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != tc.status {
			t.Fatalf("%s status=%d, want %d", tc.url, response.StatusCode, tc.status)
		}
	}
	var count int64
	if err := model.GetDB().Model(&model.MessageModel{}).Where("channel_id = ?", channel.ID).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("persisted messages=%d, want 1", count)
	}
	if err := model.InsertServiceMetricSample(&model.ServiceMetricSample{TimestampMs: 1, MessageCount: 42}); err != nil {
		t.Fatal(err)
	}
	// 阻塞首轮用户统计，确认启动只等历史快照，不等本轮重算。
	release := make(chan struct{})
	const hook = "test:pause_status_refresh"
	callbacks := model.GetDB().Callback().Query()
	if err := callbacks.Before("gorm:query").Register(hook, func(tx *gorm.DB) {
		if tx.Statement.Table == "users" {
			select {
			case <-release:
			case <-time.After(3 * time.Second):
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	defer callbacks.Remove(hook)
	ctx, cancel := context.WithCancel(context.Background())
	start := time.Now()
	done := collector.Start(ctx)
	warm, ok := collector.LatestSample()
	close(release)
	defer func() {
		cancel()
		<-done
	}()
	if time.Since(start) >= 2*time.Second || !ok || warm.MessageCount != 42 {
		t.Fatalf("startup should return the previous sample: %+v", warm)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if sample, ok := collector.LatestSample(); ok && sample.MessagesPerMinute == count {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	sample, ok := collector.LatestSample()
	if !ok || sample.MessagesPerMinute != count {
		t.Fatalf("webhook throughput must count successful writes only: sample=%+v", sample)
	}
}
