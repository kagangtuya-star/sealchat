package utils

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/knadh/koanf/v2"

	"sealchat/pkg/channelapp"
)

// NormalizeChannelAppConfig keeps old configuration files valid. Each missing,
// non-positive or unrepresentable value independently falls back to its default.
func NormalizeChannelAppConfig(cfg ChannelAppConfig) ChannelAppConfig {
	d := channelapp.DefaultLimits()
	defaults := ChannelAppConfig{
		UpdateCheckIntervalSec: 6 * 60 * 60,
		MaxActiveRuntimes:      128, MaxRuntimesPerWorld: 32,
		MaxSourceBytes: d.MaxSourceBytes, SliceBudgetMs: int(d.SliceBudget / time.Millisecond),
		InitBudgetMs: int(d.InitBudget / time.Millisecond), CallTimeoutMs: int(d.CallTimeout / time.Millisecond),
		QueueSize: d.QueueSize, MaxPending: d.MaxPending, MaxHostIO: d.MaxHostIO,
		MaxTimers: d.MaxTimers, MaxSockets: d.MaxSockets, SocketQueue: d.SocketQueue,
		MaxPayloadBytes: d.MaxPayloadBytes, MaxCallStackSize: d.MaxCallStackSize, MaxLogBytes: d.MaxLogBytes,
	}
	// A configured slice without an explicit reserve remains a hard cap.
	if cfg.SliceBudgetMs <= 0 || cfg.SliceBudgetMs > 1<<31-60001 {
		defaults.SliceBurstMs = int(d.SliceBurst / time.Millisecond)
	}
	value, fallback := reflect.ValueOf(&cfg).Elem(), reflect.ValueOf(defaults)
	for i := 0; i < value.NumField(); i++ {
		field := value.Field(i)
		if field.Kind() != reflect.Int {
			continue
		}
		// Leave room for transport envelopes and LimitReader's extra byte. Counts
		// also feed int32 runtime counters; duration multiplication must not wrap.
		max := int64(1<<31 - 4097)
		if strings.HasSuffix(value.Type().Field(i).Name, "Ms") {
			max = 1<<31 - 60001 // also representable by Node/browser timers
		}
		if field.Int() <= 0 || field.Int() > max {
			field.SetInt(fallback.Field(i).Int())
		}
	}
	return cfg
}

// RuntimeLimits is the single conversion from explicit YAML units to VM budgets.
func (cfg ChannelAppConfig) RuntimeLimits() channelapp.Limits {
	cfg = NormalizeChannelAppConfig(cfg)
	return channelapp.Limits{
		MaxSourceBytes: cfg.MaxSourceBytes, SliceBudget: time.Duration(cfg.SliceBudgetMs) * time.Millisecond,
		SliceBurst: time.Duration(cfg.SliceBurstMs) * time.Millisecond,
		InitBudget: time.Duration(cfg.InitBudgetMs) * time.Millisecond, CallTimeout: time.Duration(cfg.CallTimeoutMs) * time.Millisecond,
		QueueSize: cfg.QueueSize, MaxPending: cfg.MaxPending, MaxHostIO: cfg.MaxHostIO,
		MaxTimers: cfg.MaxTimers, MaxSockets: cfg.MaxSockets, SocketQueue: cfg.SocketQueue,
		MaxPayloadBytes: cfg.MaxPayloadBytes, MaxCallStackSize: cfg.MaxCallStackSize, MaxLogBytes: cfg.MaxLogBytes,
	}
}

// Sanitize numeric YAML values before the whole AppConfig is unmarshaled:
// malformed worker budgets must not prevent an otherwise valid server starting.
func normalizeChannelAppConfigValues(source *koanf.Koanf) {
	var cfg ChannelAppConfig
	value := reflect.ValueOf(&cfg).Elem()
	for i := 0; i < value.NumField(); i++ {
		field := value.Field(i)
		if field.Kind() != reflect.Int {
			continue
		}
		key := "channelApp." + value.Type().Field(i).Tag.Get("yaml")
		if source.Exists(key) {
			if parsed, err := strconv.ParseInt(fmt.Sprint(source.Get(key)), 10, strconv.IntSize); err == nil {
				field.SetInt(parsed)
			}
		}
	}
	cfg = NormalizeChannelAppConfig(cfg)
	value = reflect.ValueOf(cfg)
	for i := 0; i < value.NumField(); i++ {
		if field := value.Field(i); field.Kind() == reflect.Int {
			_ = source.Set("channelApp."+value.Type().Field(i).Tag.Get("yaml"), int(field.Int()))
		}
	}
}
