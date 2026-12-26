package bot

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurumiZafkiel12/RezeGuardBot/internal/captcha"
	"github.com/kurumiZafkiel12/RezeGuardBot/internal/config"
	"github.com/kurumiZafkiel12/RezeGuardBot/internal/storage"
	"github.com/mymmrac/telego"
)

type fakeDynamicStore struct {
	storage.Repository
	mu        sync.Mutex
	v         storage.Verification
	hasV      bool
	group     storage.Group
	capCfg    storage.CaptchaConfig
	budget    storage.VerifyBudget
	legacy    []storage.Verification
	penalized *storage.Case
	audits    []string
}

func (f *fakeDynamicStore) Begin(_ context.Context, v storage.Verification) (storage.Verification, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v.ID = 77
	v.State = "pending"
	f.v = v
	f.hasV = true
	return v, true, nil
}
func (f *fakeDynamicStore) SaveEntry(_ context.Context, id int64, msg int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.hasV && f.v.ID == id {
		f.v.Entry = msg
	}
	return nil
}
func (f *fakeDynamicStore) SaveVerifySentAt(_ context.Context, id, sentAtMs int64, promptID int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.hasV && f.v.ID == id {
		f.v.SentAtMs = sentAtMs
		f.v.Prompt = promptID
	}
	return nil
}
func (f *fakeDynamicStore) RecordVerifyAttempt(_ context.Context, id int64, attempts int, sentAtMs int64, promptID int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.hasV && f.v.ID == id {
		f.v.Attempts = attempts
		f.v.SentAtMs = sentAtMs
		f.v.Prompt = promptID
	}
	return nil
}
func (f *fakeDynamicStore) Verification(_ context.Context, id int64) (storage.Verification, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.hasV && f.v.ID == id {
		return f.v, nil
	}
	for _, lv := range f.legacy {
		if lv.ID == id {
			return lv, nil
		}
	}
	return storage.Verification{}, sql.ErrNoRows
}
func (f *fakeDynamicStore) Active(_ context.Context, _, _ int64) (storage.Verification, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.hasV {
		return storage.Verification{}, sql.ErrNoRows
	}
	return f.v, nil
}
func (f *fakeDynamicStore) Group(_ context.Context, _ int64) (storage.Group, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.group, nil
}
func (f *fakeDynamicStore) ScreenEntry(_ context.Context, _, _ int64) (bool, string, error) {
	return false, "", nil
}
func (f *fakeDynamicStore) UpdateJoinLogVerify(_ context.Context, _, _ int64, _ string) error {
	return nil
}
func (f *fakeDynamicStore) CaptchaConfig(_ context.Context, _ int64) (storage.CaptchaConfig, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.capCfg.TimeoutGroupSec == 0 {
		return storage.DefaultCaptchaConfig(), nil
	}
	return f.capCfg, nil
}
func (f *fakeDynamicStore) VerifyBudget(_ context.Context, group, user int64) (storage.VerifyBudget, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b := f.budget
	b.GroupID, b.UserID = group, user
	return b, nil
}
func (f *fakeDynamicStore) IncrementVerifyBudget(_ context.Context, group, user int64, now int64, limit int) (storage.VerifyBudget, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.budget.GroupID, f.budget.UserID = group, user
	f.budget.FailCount++
	f.budget.WindowStart = now
	exhausted := f.budget.FailCount >= limit
	if exhausted {
		f.budget.CooldownUntil = now + 86400
	}
	return f.budget, exhausted, nil
}
func (f *fakeDynamicStore) BeginTimeout(_ context.Context, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.hasV && f.v.ID == id {
		f.v.State = "applying"
	}
	return nil
}
func (f *fakeDynamicStore) FinishVerification(_ context.Context, id int64, state string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.hasV && f.v.ID == id {
		f.v.State = state
	}
	for i := range f.legacy {
		if f.legacy[i].ID == id {
			f.legacy[i].State = state
		}
	}
	return nil
}
func (f *fakeDynamicStore) PendingLegacyVerifications(_ context.Context) ([]storage.Verification, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]storage.Verification(nil), f.legacy...), nil
}
func (f *fakeDynamicStore) Penalize(_ context.Context, c storage.Case, id int64, _ string) (storage.Case, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := c
	cp.ID = 1
	f.penalized = &cp
	if f.hasV && f.v.ID == id {
		f.v.State = "expired"
	}
	return cp, nil
}
func (f *fakeDynamicStore) AuditAction(_ context.Context, _, _ int64, action, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.audits = append(f.audits, action)
	return nil
}
func (f *fakeDynamicStore) Trusted(_ context.Context, _, _ int64) (bool, error)         { return false, nil }
func (f *fakeDynamicStore) DryRun(_ context.Context, _ int64) (bool, error)             { return false, nil }
func (f *fakeDynamicStore) IsBlacklistedWhitelisted(_ context.Context, _, _ int64) (bool, error) {
	return false, nil
}
func (f *fakeDynamicStore) BlacklistPolicy(_ context.Context, _ int64) (storage.BlacklistPolicy, error) {
	return storage.BlacklistPolicy{}, nil
}
func (f *fakeDynamicStore) AdvancedGuard(_ context.Context, _ int64) (storage.AdvancedGuard, error) {
	return storage.AdvancedGuard{}, nil
}
func (f *fakeDynamicStore) ActiveRaid(_ context.Context, _ int64) (int64, error) { return 0, nil }
func (f *fakeDynamicStore) AntiRaidConfig(_ context.Context, _ int64) (storage.AntiRaidConfig, error) {
	return storage.AntiRaidConfig{Enabled: false}, nil
}
func (f *fakeDynamicStore) ProfileGuardConfig(_ context.Context, _ int64) (storage.ProfileGuardConfig, error) {
	return storage.ProfileGuardConfig{}, nil
}
func (f *fakeDynamicStore) AddDailyStat(_ context.Context, _ int64, _, _ string, _ int) error {
	return nil
}

type fakeSess struct{ storage.Sessions }

func (fakeSess) LegacyCaptcha(_ context.Context, _, _ int64) (int, int, error) { return 0, 0, nil }

func TestDynamicGridAntiRushOwnerBindingAndReplay(t *testing.T) {
	const groupID int64 = -1001234567890
	const targetUser int64 = 555
	const otherUser int64 = 999

	var mu sync.Mutex
	var lastAlert string
	var lastShowAlert bool
	var msgID int = 100

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		body, _ := io.ReadAll(r.Body)
		switch {
		case strings.HasSuffix(r.URL.Path, "/answerCallbackQuery"):
			var req struct {
				Text      string `json:"text"`
				ShowAlert bool   `json:"show_alert"`
			}
			_ = json.Unmarshal(body, &req)
			mu.Lock()
			lastAlert = req.Text
			lastShowAlert = req.ShowAlert
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		case strings.HasSuffix(r.URL.Path, "/sendAnimation"), strings.HasSuffix(r.URL.Path, "/sendMessage"):
			mu.Lock()
			msgID++
			id := msgID
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     true,
				"result": map[string]any{"message_id": id, "chat": map[string]any{"id": groupID, "type": "supergroup"}},
			})
		case strings.HasSuffix(r.URL.Path, "/getChatMember"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     true,
				"result": map[string]any{"status": "member", "user": map[string]any{"id": targetUser, "first_name": "Alice"}},
			})
		default:
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		}
	}))
	defer srv.Close()

	api, err := telego.NewBot("123456789:ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghi", telego.WithAPIServer(srv.URL))
	if err != nil {
		t.Fatalf("new bot: %v", err)
	}
	tokens := captcha.NewMemTokenStore()
	store := &fakeDynamicStore{
		group: storage.Group{Verify: true, Mode: storage.ModeDynamicGrid},
		v: storage.Verification{
			ID: 77, Group: groupID, User: targetUser, Deadline: time.Now().Unix() + 120,
			Mode: storage.ModeDynamicGrid, State: "pending", Prompt: 101,
			SentAtMs: time.Now().UnixMilli(), MaxAttempts: 2, MinClickMs: 600, DeliveryMode: "group",
		},
		hasV: true,
	}
	svc := &Service{
		API: api, Store: store, Sessions: fakeSess{}, CaptchaTokens: tokens,
		Config: config.Config{}, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Username: "RezeGuardBot", SelfID: 123456789,
	}

	opts := captcha.GenerateOptions("AB23CD")
	nonce, cbs, optIDs, err := captcha.IssueGridTokens(context.Background(), tokens, groupID, targetUser, 77, opts, "AB23CD", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	svc.recordGridBatch(77, nonce, optIDs)

	var correctCB string
	for i, opt := range opts {
		if opt == "AB23CD" {
			correctCB = cbs[i]
		}
	}

	// 1. Non-owner click MUST be rejected with exact message and MUST NOT mutate attempts or burn token.
	err = svc.handleDynamicGridCallback(context.Background(), &telego.CallbackQuery{
		ID: "cb1", Data: correctCB, From: telego.User{ID: otherUser},
		Message: &telego.Message{MessageID: 101, Chat: telego.Chat{ID: groupID, Type: telego.ChatTypeSupergroup}},
	})
	if err != nil {
		t.Fatalf("other user callback err: %v", err)
	}
	if lastAlert != "该验证仅限本人操作" || !lastShowAlert {
		t.Fatalf("unexpected non-owner alert=%q show_alert=%v", lastAlert, lastShowAlert)
	}
	if store.v.Attempts != 0 {
		t.Fatalf("non-owner click must not increment attempts, got %d", store.v.Attempts)
	}

	// 2. Owner clicks within < 600ms (rush click) -> counted as failure + rotated!
	err = svc.handleDynamicGridCallback(context.Background(), &telego.CallbackQuery{
		ID: "cb2", Data: correctCB, From: telego.User{ID: targetUser},
		Message: &telego.Message{MessageID: 101, Chat: telego.Chat{ID: groupID, Type: telego.ChatTypeSupergroup}},
	})
	if err != nil {
		t.Fatalf("rush callback err: %v", err)
	}
	if !strings.Contains(lastAlert, "防抢点") || lastShowAlert || store.v.Attempts != 1 || store.budget.FailCount != 1 {
		t.Fatalf("expected rush click failure & rotation without alert, alert=%q show_alert=%v attempts=%d budget=%d", lastAlert, lastShowAlert, store.v.Attempts, store.budget.FailCount)
	}

	// 3. Replaying old callback_data MUST fail.
	err = svc.handleDynamicGridCallback(context.Background(), &telego.CallbackQuery{
		ID: "cb3", Data: correctCB, From: telego.User{ID: targetUser},
		Message: &telego.Message{MessageID: 101, Chat: telego.Chat{ID: groupID, Type: telego.ChatTypeSupergroup}},
	})
	if err != nil {
		t.Fatalf("replay callback err: %v", err)
	}
	if !strings.Contains(lastAlert, "已失效") || lastShowAlert {
		t.Fatalf("expected replay rejection without alert, got %q show_alert=%v", lastAlert, lastShowAlert)
	}
}

func TestReissueMigratedVerifications(t *testing.T) {
	const groupID int64 = -1001234567890
	const userID int64 = 555

	var sentAnim bool
	var deletedOld bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/deleteMessage"):
			deletedOld = true
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		case strings.HasSuffix(r.URL.Path, "/getChatMember"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     true,
				"result": map[string]any{"status": "member", "user": map[string]any{"id": userID, "first_name": "Bob"}},
			})
		case strings.HasSuffix(r.URL.Path, "/sendAnimation"):
			sentAnim = true
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     true,
				"result": map[string]any{"message_id": 200, "chat": map[string]any{"id": groupID, "type": "supergroup"}},
			})
		default:
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		}
	}))
	defer srv.Close()

	api, err := telego.NewBot("123456789:ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghi", telego.WithAPIServer(srv.URL))
	if err != nil {
		t.Fatalf("new bot: %v", err)
	}
	store := &fakeDynamicStore{
		group: storage.Group{Verify: true, Mode: storage.ModeDynamicGrid},
		legacy: []storage.Verification{
			{ID: 12, Group: groupID, User: userID, Mode: "compute", State: "pending", Prompt: 88},
		},
	}
	svc := &Service{
		API: api, Store: store, Sessions: fakeSess{}, CaptchaTokens: captcha.NewMemTokenStore(),
		Config: config.Config{}, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Username: "RezeGuardBot", SelfID: 123456789,
	}
	svc.ReissueMigratedVerifications(context.Background())

	if !deletedOld || !sentAnim || store.legacy[0].State != "migrated_cancelled" {
		t.Fatalf("expected old card deleted, marked migrated_cancelled, and new GIF sent; del=%v anim=%v state=%q",
			deletedOld, sentAnim, store.legacy[0].State)
	}
}
