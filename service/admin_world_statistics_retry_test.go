package service

import (
	"errors"
	"testing"
	"time"

	"sealchat/model"
)

func TestAdminWorldStatisticsColdRetry(t *testing.T) {
	now := time.Now()
	builds := 0
	cache := adminWorldStatisticsCache{
		now: func() time.Time { return now },
		build: func() (*adminWorldStatisticsSnapshot, error) {
			builds++
			if builds == 1 {
				return nil, model.ErrStatsBusy
			}
			return &adminWorldStatisticsSnapshot{}, nil
		},
	}
	if _, err := cache.get(); !errors.Is(err, model.ErrStatsBusy) {
		t.Fatal(err)
	}
	now = now.Add(time.Minute - time.Millisecond)
	for range 10 {
		if snapshot, err := cache.get(); snapshot != nil || !errors.Is(err, model.ErrStatsBusy) || builds != 1 {
			t.Fatalf("cold retry: snapshot=%v err=%v builds=%d", snapshot, err, builds)
		}
	}
	now = now.Add(time.Millisecond)
	if snapshot, err := cache.get(); snapshot == nil || err != nil || builds != 2 {
		t.Fatalf("after cooldown: snapshot=%v err=%v builds=%d", snapshot, err, builds)
	}
}

func TestAdminWorldStatisticsBusyKeepsLiveOnline(t *testing.T) {
	now := time.Now()
	builds := 0
	cache := adminWorldStatisticsCache{
		now: func() time.Time { return now },
		build: func() (*adminWorldStatisticsSnapshot, error) {
			builds++
			if builds > 1 {
				return nil, model.ErrStatsBusy
			}
			return &adminWorldStatisticsSnapshot{entries: []adminWorldStatisticsEntry{
				{item: adminWorldStatisticsItem{ID: "w", MessageCount: 12}},
			}}, nil
		},
	}
	first, err := cache.get()
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(adminWorldStatisticsTTL)
	for online := 1; online <= 2; online++ {
		result, err := cache.list(AdminWorldStatisticsQuery{}, func() map[string]int {
			return map[string]int{"w": online}
		})
		if err != nil || builds != 2 || result.GeneratedAt != first.generatedAt.UnixMilli() ||
			len(result.Items) != 1 || result.Items[0].OnlineCount != online || result.Items[0].MessageCount != 12 {
			t.Fatalf("fallback: result=%+v err=%v builds=%d", result, err, builds)
		}
		now = now.Add(45 * time.Second)
	}
}
