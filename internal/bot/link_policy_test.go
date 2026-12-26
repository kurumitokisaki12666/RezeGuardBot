package bot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurumiZafkiel12/RezeGuardBot/internal/config"
	"github.com/kurumiZafkiel12/RezeGuardBot/internal/storage"
	"github.com/mymmrac/telego"
)

type fakeLinkStore struct {
	storage.Repository
	mu        sync.Mutex
	guard     storage.AdvancedGuard
	content   storage.ContentPolicy
	warns     int
	linkWarns int
	audits    []string
	stats     map[string]int
	cases     []storage.Case
	nextCase  int64
}

func (f *fakeLinkStore) DryRun(_ context.Context, _ int64) (bool, error)      { return false, nil }
func (f *fakeLinkStore) Trusted(_ context.Context, _, _ int64) (bool, error)  { return false, nil }
func (f *fakeLinkStore) Group(_ context.Context, _ int64) (storage.Group, error) {
	return storage.Group{Name: "TestGroup"}, nil
}
func (f *fakeLinkStore) ContentPolicy(_ context.Context, _ int64) (storage.ContentPolicy, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.content, nil
}
func (f *fakeLinkStore) AdvancedGuard(_ context.Context, _ int64) (storage.AdvancedGuard, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.guard, nil
}
func (f *fakeLinkStore) SaveAdvancedGuard(_ context.Context, _ int64, g storage.AdvancedGuard) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.guard = g
	return nil
}
func (f *fakeLinkStore) AuditAction(_ context.Context, _, _ int64, action, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.audits = append(f.audits, action)
	return nil
}
func (f *fakeLinkStore) AddDailyStat(_ context.Context, _ int64, _, field string, delta int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.stats == nil {
		f.stats = map[string]int{}
	}
	f.stats[field] += delta
	return nil
}
func (f *fakeLinkStore) AddWarn(_ context.Context, _, _ int64) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.warns++
	return f.warns, nil
}
func (f *fakeLinkStore) ResetWarn(_ context.Context, _, _ int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.warns = 0
	return nil
}
func (f *fakeLinkStore) AddLinkWarn(_ context.Context, _, _ int64) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.linkWarns++
	return f.linkWarns, nil
}
func (f *fakeLinkStore) ReserveSanction(_ context.Context, c storage.Case) (storage.Case, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextCase++
	c.ID = f.nextCase
	c.State = "applying"
	f.cases = append(f.cases, c)
	return c, nil
}
func (f *fakeLinkStore) ConfirmSanction(_ context.Context, _ storage.Case, _ string) error {
	return nil
}
func (f *fakeLinkStore) Supersede(_ context.Context, _, _, _ int64) error { return nil }
func (f *fakeLinkStore) TrackTimed(_ context.Context, _ int64, _ int, _ int64, _ bool) error {
	return nil
}
func (f *fakeLinkStore) LatestCase(_ context.Context, _, _ int64) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.nextCase, nil
}
func (f *fakeLinkStore) CanNotify(_ context.Context, _ int64) (bool, error) { return false, nil }
func (f *fakeLinkStore) RegisterNoticeCard(_ context.Context, _, _ int64, _ string, _ int) error {
	return nil
}

func newLinkTestService(t *testing.T, store *fakeLinkStore) (*Service, *[]string, *sync.Mutex) {
	t.Helper()
	var mu sync.Mutex
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, r.URL.Path)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/getChatMember"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true, "result": map[string]any{"status": "member", "user": map[string]any{"id": 100, "first_name": "Bob"}},
			})
		case strings.HasSuffix(r.URL.Path, "/getChat"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"id": -1001, "type": "supergroup", "title": "TestGroup"}})
		case strings.HasSuffix(r.URL.Path, "/getChatAdministrators"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": []any{}})
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"message_id": 500, "date": time.Now().Unix(), "chat": map[string]any{"id": -1001, "type": "supergroup"}}})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": true})
		}
	}))
	t.Cleanup(srv.Close)
	api, err := telego.NewBot("123456789:TEST_TOKEN_NOT_REAL_000000000000000", telego.WithAPIServer(srv.URL))
	if err != nil {
		t.Fatalf("telego.NewBot: %v", err)
	}
	var cfg config.Config
	cfg.Groups.Status = "close"
	return &Service{API: api, Store: store, Config: cfg, SelfID: 999}, &calls, &mu
}

func countCall(calls *[]string, mu *sync.Mutex, suffix string) int {
	mu.Lock()
	defer mu.Unlock()
	n := 0
	for _, c := range *calls {
		if strings.HasSuffix(c, suffix) {
			n++
		}
	}
	return n
}

func TestPureLinkNoBanAndBatchEscalation(t *testing.T) {
	// 1. Pure links sent 10 times with default LinkAction="delete" NEVER ban/kick/mute and NEVER touch ban warns.
	store := &fakeLinkStore{
		guard: storage.AdvancedGuard{
			LockLink: true, AutoWarn: true, WarnLimit: 3, WarnAction: "ban",
			LinkAction: "delete", LinkBatchLimit: 5,
		},
	}
	svc, calls, mu := newLinkTestService(t, store)
	for i := 1; i <= 10; i++ {
		msg := &telego.Message{
			MessageID: i, Chat: telego.Chat{ID: -1001, Type: telego.ChatTypeSupergroup},
			From: &telego.User{ID: 100, FirstName: "Bob"},
			Text: "看看这个网页 https://example.org/doc",
		}
		if _, err := svc.enforceAdvanced(context.Background(), msg, msg.Text, false); err != nil {
			t.Fatalf("pure link #%d failed: %v", i, err)
		}
	}
	if store.warns != 0 || store.linkWarns != 10 {
		t.Fatalf("expected warns=0 linkWarns=10, got warns=%d linkWarns=%d", store.warns, store.linkWarns)
	}
	if store.stats["block_link"] != 10 {
		t.Fatalf("expected block_link=10, got %d", store.stats["block_link"])
	}
	if countCall(calls, mu, "/banChatMember") != 0 || countCall(calls, mu, "/restrictChatMember") != 0 {
		t.Fatalf("pure link must never ban or restrict in delete mode")
	}

	// 2. LinkAction="mute_10m" and "mute_1h" restrict (mute) without banning or touching ban warns.
	for _, act := range []string{"mute_10m", "mute_1h"} {
		st2 := &fakeLinkStore{
			guard: storage.AdvancedGuard{
				LockLink: true, AutoWarn: true, WarnLimit: 2, WarnAction: "ban",
				LinkAction: act, LinkBatchLimit: 5,
			},
		}
		s2, c2, m2 := newLinkTestService(t, st2)
		msg := &telego.Message{
			MessageID: 20, Chat: telego.Chat{ID: -1001, Type: telego.ChatTypeSupergroup},
			From: &telego.User{ID: 100, FirstName: "Bob"},
			Text: "https://example.org/share",
		}
		if _, err := s2.enforceAdvanced(context.Background(), msg, msg.Text, false); err != nil {
			t.Fatalf("%s failed: %v", act, err)
		}
		if st2.warns != 0 || countCall(c2, m2, "/banChatMember") != 0 || countCall(c2, m2, "/restrictChatMember") != 1 {
			t.Fatalf("%s expected mute-only without ban/warns; warns=%d bans=%d mutes=%d",
				act, st2.warns, countCall(c2, m2, "/banChatMember"), countCall(c2, m2, "/restrictChatMember"))
		}
		if len(st2.cases) != 1 || st2.cases[0].Kind != "mute" {
			t.Fatalf("%s expected mute case recorded, got %+v", act, st2.cases)
		}
	}

	// 3. Link + ad text falls through to BuiltinAds and bans normally.
	st3 := &fakeLinkStore{
		guard: storage.AdvancedGuard{
			BuiltinAds: true, BuiltinAction: "ban", LockLink: true,
			LinkAction: "delete", LinkBatchLimit: 5,
		},
	}
	s3, c3, m3 := newLinkTestService(t, st3)
	adMsg := &telego.Message{
		MessageID: 30, Chat: telego.Chat{ID: -1001, Type: telego.ChatTypeSupergroup},
		From: &telego.User{ID: 100, FirstName: "Spam"},
		Text: "日入600 OOO 私聊我 https://example.org",
	}
	if _, err := s3.enforceAdvanced(context.Background(), adMsg, adMsg.Text, false); err != nil {
		t.Fatalf("link+ad failed: %v", err)
	}
	if countCall(c3, m3, "/banChatMember") != 1 {
		t.Fatalf("expected link+ad copy to trigger banChatMember, got %d", countCall(c3, m3, "/banChatMember"))
	}

	// 4. High-risk links: 1..4 stay pure link; 5th within 10 minutes escalates to full warning ladder.
	st4 := &fakeLinkStore{
		content: storage.ContentPolicy{Links: true},
		guard: storage.AdvancedGuard{
			AutoWarn: true, WarnLimit: 2, WarnAction: "ban",
			LinkAction: "delete", LinkBatchLimit: 5,
		},
		warns: 1,
	}
	s4, c4, m4 := newLinkTestService(t, st4)
	for i := 1; i <= 4; i++ {
		msg := &telego.Message{
			MessageID: 40 + i, Chat: telego.Chat{ID: -1001, Type: telego.ChatTypeSupergroup},
			From: &telego.User{ID: 100, FirstName: "Bob"},
			Text: "https://t.me/+fakeinvite123",
		}
		if _, err := s4.contentModeration(context.Background(), msg, msg.Text, false); err != nil {
			t.Fatalf("high-risk #%d failed: %v", i, err)
		}
	}
	if st4.warns != 1 || countCall(c4, m4, "/banChatMember") != 0 {
		t.Fatalf("first 4 high-risk links must stay pure-link (warns=%d bans=%d)", st4.warns, countCall(c4, m4, "/banChatMember"))
	}
	fifth := &telego.Message{
		MessageID: 45, Chat: telego.Chat{ID: -1001, Type: telego.ChatTypeSupergroup},
		From: &telego.User{ID: 100, FirstName: "Bob"},
		Text: "https://t.me/+fakeinvite123",
	}
	if _, err := s4.contentModeration(context.Background(), fifth, fifth.Text, false); err != nil {
		t.Fatalf("high-risk #5 failed: %v", err)
	}
	if st4.warns != 0 || countCall(c4, m4, "/banChatMember") != 1 {
		t.Fatalf("5th high-risk link within 10m must escalate to full ladder and reset warns after ban (warns=%d bans=%d)", st4.warns, countCall(c4, m4, "/banChatMember"))
	}

	// 5. Window expiry check.
	base := time.Now()
	if got := s4.recordHighRiskLink(-1002, 200, base); got != 1 {
		t.Fatalf("expected 1, got %d", got)
	}
	if got := s4.recordHighRiskLink(-1002, 200, base.Add(11*time.Minute)); got != 1 {
		t.Fatalf("expected counter reset after 10m window, got %d", got)
	}
}

func TestLinkPanelControlsCycle(t *testing.T) {
	store := &fakeLinkStore{guard: storage.AdvancedGuard{LinkAction: "delete", LinkBatchLimit: 5}}
	svc, _, _ := newLinkTestService(t, store)
	owner := &telego.ChatMemberOwner{User: telego.User{ID: 777}}
	wantActs := []string{"mute_10m", "mute_1h", "delete"}
	for _, want := range wantActs {
		if _, _, err := svc.applyPanelAction(context.Background(), -1001, 777, owner, []string{"guard", "linkact"}); err != nil {
			t.Fatalf("linkact failed: %v", err)
		}
		if store.guard.LinkAction != want {
			t.Fatalf("LinkAction=%q, want %q", store.guard.LinkAction, want)
		}
	}
	wantLimits := []int{8, 10, 3, 5}
	for _, want := range wantLimits {
		if _, _, err := svc.applyPanelAction(context.Background(), -1001, 777, owner, []string{"guard", "linkbatch"}); err != nil {
			t.Fatalf("linkbatch failed: %v", err)
		}
		if store.guard.LinkBatchLimit != want {
			t.Fatalf("LinkBatchLimit=%d, want %d", store.guard.LinkBatchLimit, want)
		}
	}
}
