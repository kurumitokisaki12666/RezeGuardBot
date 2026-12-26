package bot

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurumiZafkiel12/RezeGuardBot/internal/blacklist"
	"github.com/kurumiZafkiel12/RezeGuardBot/internal/config"
	"github.com/kurumiZafkiel12/RezeGuardBot/internal/storage"
	"github.com/mymmrac/telego"
)

type fakeBlacklistStore struct {
	storage.Repository
	mu          sync.Mutex
	entry       storage.Entry
	policy      storage.BlacklistPolicy
	whitelisted bool
	globalBan   bool
	audits      []string
	entryState  string
	entryPrompt int
}

func (f *fakeBlacklistStore) Entry(_ context.Context, id int64) (storage.Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e := f.entry
	e.ID = id
	return e, nil
}
func (f *fakeBlacklistStore) LatestEntry(_ context.Context, _ storage.Entry) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.entry.ID, nil
}
func (f *fakeBlacklistStore) Community(_ context.Context, _ int64) (storage.Community, error) {
	return storage.Community{Entry: true}, nil
}
func (f *fakeBlacklistStore) ScreenEntry(_ context.Context, _, _ int64) (bool, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.globalBan, "", nil
}
func (f *fakeBlacklistStore) SetEntry(_ context.Context, _ storage.Entry, state string, _ int64, prompt int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.entryState = state
	f.entryPrompt = prompt
	f.entry.State = state
	f.entry.Prompt = prompt
	return nil
}
func (f *fakeBlacklistStore) IsBlacklistedWhitelisted(_ context.Context, _, _ int64) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.whitelisted, nil
}
func (f *fakeBlacklistStore) Trusted(_ context.Context, _, _ int64) (bool, error) { return false, nil }
func (f *fakeBlacklistStore) BlacklistPolicy(_ context.Context, _ int64) (storage.BlacklistPolicy, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.policy, nil
}
func (f *fakeBlacklistStore) AuditAction(_ context.Context, _, _ int64, action, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.audits = append(f.audits, action)
	return nil
}
func (f *fakeBlacklistStore) ProfileGuardConfig(_ context.Context, _ int64) (storage.ProfileGuardConfig, error) {
	return storage.ProfileGuardConfig{}, nil
}

func TestAdvanceEntryCASFailOpenDoesNotStallRealUser(t *testing.T) {
	// Mock CAS returning 401 Unauthorized.
	casSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"ok":false}`))
	}))
	defer casSrv.Close()

	// Mock Telegram API accepting sendMessage.
	var sentDM bool
	tgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/sendMessage") || strings.HasSuffix(r.URL.Path, "/sendAnimation") {
			sentDM = true
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     true,
				"result": map[string]any{"message_id": 501, "chat": map[string]any{"id": 777, "type": "private"}},
			})
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
	}))
	defer tgSrv.Close()

	api, err := telego.NewBot("123456789:ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghi", telego.WithAPIServer(tgSrv.URL))
	if err != nil {
		t.Fatalf("new bot: %v", err)
	}
	now := time.Now().Unix()
	store := &fakeBlacklistStore{
		entry: storage.Entry{
			ID: 1, Group: -100123, User: 777, DM: 777,
			Requested: now, Expires: now + 240, A: 3, B: 4, First: "RealUser", State: "screen",
		},
		policy: storage.BlacklistPolicy{CASEnabled: true, LOLSEnabled: true, MediumAction: "strict_captcha"},
	}
	svc := &Service{
		API:   api,
		Store: store,
		Blacklist: &blacklist.Fusion{
			CAS:          blacklist.NewCASProvider("bad-key", casSrv.URL, casSrv.Client()),
			TotalTimeout: 2 * time.Second,
		},
		Config: config.Config{},
		Log:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		SelfID: 123456789,
	}

	start := time.Now()
	if err := svc.advanceEntry(context.Background(), store.entry, now); err != nil {
		t.Fatalf("advanceEntry failed: %v", err)
	}
	if elapsed := time.Since(start); elapsed >= 2*time.Second {
		t.Fatalf("advanceEntry took too long: %s", elapsed)
	}
	if !sentDM || store.entryState != "prompt" || store.entryPrompt != 501 {
		t.Fatalf("expected CAS 401 to fail open straight to prompt, got sentDM=%v state=%q prompt=%d", sentDM, store.entryState, store.entryPrompt)
	}
}
