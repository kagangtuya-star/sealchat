package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"

	"sealchat/model"
)

func newMessageSearchTestApp(t *testing.T) *fiber.App {
	t.Helper()
	initMessageRemoveBatchTestDB(t)
	// 等待异步建索引结束，再独占测试库的唯一连接或写入搜索样本。
	db := model.GetDB()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var ready bool
		if db.Migrator().HasTable("fts_version_records") &&
			db.Raw("SELECT EXISTS(SELECT 1 FROM fts_version_records WHERE key = 'messages_fts' AND status = 'ready')").Row().Scan(&ready) == nil && ready {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("SQLite FTS initialization timed out")
		}
		time.Sleep(10 * time.Millisecond)
	}
	app := fiber.New()
	channel := &messageSearchChannelRef{ID: "search", Name: "Search"}
	app.Get("/:mode", func(c *fiber.Ctx) error {
		if c.Query("timeout") != "" {
			ctx, cancel := context.WithTimeout(c.UserContext(), 100*time.Millisecond)
			defer cancel()
			c.SetUserContext(ctx)
		}
		if c.Params("mode") == "refine" {
			return executeChannelMessageSearchRefine(c, channel.ID, "", channel)
		}
		return executeChannelMessageSearch(c, channel.ID, "", channel)
	})
	return app
}

func TestSQLiteMessageSearchBudget(t *testing.T) {
	app := newMessageSearchTestApp(t)
	pool, err := model.GetDB().DB()
	if err != nil {
		t.Fatal(err)
	}
	held, err := pool.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()

	request := func(path string, want int) error {
		resp, err := app.Test(httptest.NewRequest(http.MethodGet, path, nil), 3000)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode != want || (want == 429 && resp.Header.Get("Retry-After") != "3") {
			return fmt.Errorf("%s: status=%d retry=%q", path, resp.StatusCode, resp.Header.Get("Retry-After"))
		}
		return nil
	}
	if err := request("/search?keyword=abc&timeout=1", 429); err != nil {
		t.Fatal(err)
	}
	if !model.SQLiteFTSReady() {
		t.Fatal("pool timeout disabled FTS")
	}

	// One search waits for a connection. All other searches must stop before the pool.
	before := pool.Stats().WaitCount
	first := make(chan error, 1)
	go func() { first <- request("/search?keyword=abc", 200) }()
	deadline := time.Now().Add(time.Second)
	for pool.Stats().WaitCount == before && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	results := make(chan error, 19)
	for range cap(results) {
		go func() { results <- request("/refine?base_keyword=abc&keyword=def", 429) }()
	}
	for range cap(results) {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	if waits := pool.Stats().WaitCount - before; waits != 1 {
		t.Errorf("searches queued at DB: %d, want 1", waits)
	}
	held.Close()
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if err := request("/refine?base_keyword=abc&keyword=def", 200); err != nil {
		t.Fatal(err)
	}
}

func TestSQLiteMessageSearchResults(t *testing.T) {
	app := newMessageSearchTestApp(t)
	createMessageRemoveBatchTestUser(t, "sender")
	createMessageRemoveBatchTestMember(t, "search", "sender")
	for i, content := range []string{"消息甲", "消失的消息乙", "消息丙", "example", "消息密语 example"} {
		msg := &model.MessageModel{
			StringPKBaseModel: model.StringPKBaseModel{ID: fmt.Sprint(i)},
			ChannelID:         "search", Content: content, DisplayOrder: float64(i), IsWhisper: i == 4,
			UserID: "sender", MemberID: "mem-sender", WhisperTo: "recipient",
		}
		if err := model.GetDB().Create(msg).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		path, id string
		total    int64
	}{
		{"/search?keyword=消息&page_size=1&page=2", "1", 3},
		{"/refine?base_keyword=消息&keyword=丙", "2", 1},
		{"/search?keyword=exam", "3", 1},
	} {
		resp, err := app.Test(httptest.NewRequest(http.MethodGet, tc.path, nil))
		if err != nil {
			t.Fatal(err)
		}
		var result messageSearchResponse
		err = json.NewDecoder(resp.Body).Decode(&result)
		resp.Body.Close()
		if err != nil || resp.StatusCode != 200 || result.Total != tc.total || len(result.Items) != 1 || result.Items[0].ID != tc.id {
			t.Fatalf("%s: status=%d result=%+v err=%v", tc.path, resp.StatusCode, result, err)
		}
		item := result.Items[0]
		if item.User == nil || item.User.ID != "sender" || item.SenderName != "member_sender" || item.CreatedAt <= 0 {
			t.Fatalf("message associations or timestamp lost: %+v", item)
		}
		if tc.id == "3" && result.Metadata["search_backend"] != backendSQLiteFTS {
			t.Fatalf("unexpected FTS fallback: %v", result.Metadata)
		}
	}
}

func TestShouldForceLikeFallback(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name    string
		keyword string
		mode    string
		expect  bool
	}{
		{
			name:    "fuzzy with chinese",
			keyword: "测试",
			mode:    "fuzzy",
			expect:  true,
		},
		{
			name:    "fuzzy with mixed cjk and ascii",
			keyword: "abc测试123",
			mode:    "fuzzy",
			expect:  true,
		},
		{
			name:    "exact with chinese",
			keyword: "测试",
			mode:    "exact",
			expect:  false,
		},
		{
			name:    "fuzzy with ascii only",
			keyword: "hello world",
			mode:    "fuzzy",
			expect:  false,
		},
	}

	for _, tc := range testCases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := shouldForceLikeFallback(tc.keyword, tc.mode)
			if got != tc.expect {
				t.Fatalf("shouldForceLikeFallback(%q, %q) = %v, want %v", tc.keyword, tc.mode, got, tc.expect)
			}
		})
	}
}

func TestBuildSnippetNormalizesRichContentToPlainText(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		input    string
		limit    int
		expected string
	}{
		{
			name:     "html with br tag",
			input:    `<p>第一行<br />第二行</p>`,
			limit:    280,
			expected: "第一行 第二行",
		},
		{
			name: "tiptap json",
			input: `{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"状态 "},{"type":"text","marks":[{"type":"bold"}],"text":"完成"}]},{"type":"paragraph","content":[{"type":"text","text":"继续"}]}]}`,
			limit: 280,
			expected: "状态 完成 继续",
		},
		{
			name:     "at tag",
			input:    `<at id="all" name="全体成员" />` + "\n" + `开始`,
			limit:    280,
			expected: "@全体成员 开始",
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := buildSnippet(tc.input, tc.limit)
			if got != tc.expected {
				t.Fatalf("buildSnippet() = %q, want %q", got, tc.expected)
			}
			if strings.ContainsAny(got, "<>{}") {
				t.Fatalf("buildSnippet() should return plain text, got %q", got)
			}
		})
	}
}

func TestBuildSnippetTruncatesByRuneLength(t *testing.T) {
	t.Parallel()

	got := buildSnippet("你好世界和平", 4)
	want := "你好世界…"
	if got != want {
		t.Fatalf("buildSnippet() = %q, want %q", got, want)
	}
}
