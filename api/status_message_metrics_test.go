package api

import (
	"context"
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
