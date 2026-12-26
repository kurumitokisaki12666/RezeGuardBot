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

type fakePrivateVerifyStore struct {
	storage.Repository
	mu        sync.Mutex
	v         storage.Verification
	hasV      bool
	group     storage.Group
	penalized *storage.Case
}

func (f *fakePrivateVerifyStore) Begin(_ context.Context, v storage.Verification) (storage.Verification, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v.ID = 77
	v.State = "pending"
	f.v = v
	f.hasV = true
	return v, true, nil
}
func (f *fakePrivateVerifyStore) SaveEntry(_ context.Context, id int64, msg int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.hasV && f.v.ID == id {
		f.v.Entry = msg
	}
	return nil
}
func (f *fakePrivateVerifyStore) SaveVerifySentAt(_ context.Context, id, sentAtMs int64, promptID int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.hasV && f.v.ID == id {
		f.v.Prompt = promptID
		f.v.SentAtMs = sentAtMs
	}
	return nil
}
func (f *fakePrivateVerifyStore) Verification(_ context.Context, id int64) (storage.Verification, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.hasV || f.v.ID != id {
		return storage.Verification{}, sql.ErrNoRows
	}
	return f.v, nil
}
func (f *fakePrivateVerifyStore) Active(_ context.Context, _, _ int64) (storage.Verification, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.hasV {
		return storage.Verification{}, sql.ErrNoRows
	}
	return f.v, nil
}
func (f *fakePrivateVerifyStore) Group(_ context.Context, _ int64) (storage.Group, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.group, nil
}
func (f *fakePrivateVerifyStore) CaptchaConfig(_ context.Context, _ int64) (storage.CaptchaConfig, error) {
	return storage.DefaultCaptchaConfig(), nil
}
func (f *fakePrivateVerifyStore) BeginTimeout(_ context.Context, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.hasV && f.v.ID == id {
		f.v.State = "applying"
	}
	return nil
}
func (f *fakePrivateVerifyStore) Penalize(_ context.Context, c storage.Case, id int64, _ string) (storage.Case, error) {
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
func (f *fakePrivateVerifyStore) FinishVerification(_ context.Context, id int64, state string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.hasV && f.v.ID == id {
		f.v.State = state
	}
	return nil
}
func (f *fakePrivateVerifyStore) AuditAction(_ context.Context, _, _ int64, _, _ string) error {
	return nil
}
func (f *fakePrivateVerifyStore) AddDailyStat(_ context.Context, _ int64, _, _ string, _ int) error {
	return nil
}

func TestManualVerify24hDynamicGridLifecycleAndTelegramLinks(t *testing.T) {
	const groupID int64 = -1001234567890
	const targetUser int64 = 555

	var mu sync.Mutex
	banned, unbanned, sentAnim := false, false, false
	nextMsgID := 300
	var store *fakePrivateVerifyStore

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		body, _ := io.ReadAll(r.Body)
		switch {
		case strings.HasSuffix(r.URL.Path, "/restrictChatMember"):
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		case strings.HasSuffix(r.URL.Path, "/banChatMember"):
			mu.Lock()
			banned = true
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		case strings.HasSuffix(r.URL.Path, "/unbanChatMember"):
			mu.Lock()
			unbanned = true
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		case strings.HasSuffix(r.URL.Path, "/getChatMember"):
			store.mu.Lock()
			until := store.v.MuteUntil
			store.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"result": map[string]any{
					"status":                    "restricted",
					"is_member":                 true,
					"until_date":                until,
					"can_send_messages":         false,
					"can_send_audios":           false,
					"can_send_documents":        false,
					"can_send_photos":           false,
					"can_send_videos":           false,
					"can_send_video_notes":      false,
					"can_send_voice_notes":      false,
					"can_send_polls":            false,
					"can_send_other_messages":   false,
					"can_add_web_page_previews": false,
					"user":                      map[string]any{"id": targetUser, "is_bot": false, "first_name": "Suspicious"},
				},
			})
		case strings.HasSuffix(r.URL.Path, "/sendAnimation"):
			mu.Lock()
			sentAnim = true
			nextMsgID++
			id := nextMsgID
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     true,
				"result": map[string]any{"message_id": id, "chat": map[string]any{"id": targetUser, "type": "private"}},
			})
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			var m struct {
				ChatID int64 `json:"chat_id"`
			}
			_ = json.Unmarshal(body, &m)
			mu.Lock()
			nextMsgID++
			id := nextMsgID
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     true,
				"result": map[string]any{"message_id": id, "chat": map[string]any{"id": m.ChatID, "type": "supergroup"}},
			})
		case strings.HasSuffix(r.URL.Path, "/getChat"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"result": map[string]any{
					"id":          groupID,
					"type":        "supergroup",
					"invite_link": "https://t.me/+OwnGroupOfficialInvite",
				},
			})
		default:
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		}
	}))
	defer srv.Close()

	botAPI, err := telego.NewBot("123456789:ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghi", telego.WithAPIServer(srv.URL))
	if err != nil {
		t.Fatalf("new bot: %v", err)
	}
	store = &fakePrivateVerifyStore{
		group: storage.Group{Verify: false, Mode: "off"},
	}
	svc := &Service{
		API:           botAPI,
		Store:         store,
		CaptchaTokens: captcha.NewMemTokenStore(),
		Config:        config.Config{},
		Log:           slog.New(slog.NewTextHandler(io.Discard, nil)),
		Username:      "RezeGuardBot",
		SelfID:        123456789,
	}

	// 1. Admin triggers /reverify -> 24h deadline, group jump-link sent.
	if err := svc.startManualVerify(context.Background(), groupID, 111, telego.User{ID: targetUser, FirstName: "Suspicious"}); err != nil {
		t.Fatalf("startManualVerify: %v", err)
	}
	if store.v.Mode != storage.ModeManualVerify || store.v.Entry == 0 {
		t.Fatalf("expected manualVerify with group entry, got %+v", store.v)
	}

	// 2. Non-target user clicking jump link gets rejected without setting prompt.
	if err := svc.openHigh(context.Background(), 999, "77"); err != nil {
		t.Fatalf("openHigh other: %v", err)
	}
	if store.v.Prompt != 0 {
		t.Fatal("other user must not trigger DM prompt")
	}

	// 3. Target user opens DM jump-link even with group Verify=false -> receives animated GIF 3x3 grid.
	if err := svc.openHigh(context.Background(), targetUser, "77"); err != nil {
		t.Fatalf("openHigh manualVerify: %v", err)
	}
	if !sentAnim || store.v.Prompt == 0 || store.v.SentAtMs == 0 {
		t.Fatalf("expected animated GIF sent with sent_at_ms recorded, sentAnim=%v prompt=%d sentAt=%d", sentAnim, store.v.Prompt, store.v.SentAtMs)
	}

	// 4. 24h expires -> auto-kicks (Ban + Unban).
	store.mu.Lock()
	store.v.Deadline = time.Now().Unix() - 1
	store.mu.Unlock()
	if err := svc.timeout(context.Background(), 77); err != nil {
		t.Fatalf("timeout manualVerify: %v", err)
	}
	if !banned || !unbanned || store.v.State != "expired" {
		t.Fatalf("expected kick on 24h timeout, banned=%v unbanned=%v state=%s", banned, unbanned, store.v.State)
	}

	// 5. Safe/blocked Telegram link regression checks.
	safeLinkTexts := []string{
		"https://macos.telegram.org/#fast",
		"https://t.me/nft/FinePen-38535",
		"https://t.me/+OwnGroupOfficialInvite",
		"https://t.me/c/1234567890/42",
	}
	for _, txt := range safeLinkTexts {
		msg := &telego.Message{Chat: telego.Chat{ID: groupID, Type: telego.ChatTypeSupergroup}, Text: txt}
		blocked, err := svc.blockedLinks(context.Background(), msg, messageLinks(msg, msg.Text), "")
		if err != nil || blocked {
			t.Fatalf("safe link %q must not be blocked", txt)
		}
	}
	blockedLinkTexts := []string{
		"https://t.me/+ExternalPoachingInvite99",
		"https://t.me/addlist/SpamFolderSlug",
		"进群领福利 https://t.me/external_spam_channel/12",
	}
	for _, txt := range blockedLinkTexts {
		msg := &telego.Message{Chat: telego.Chat{ID: groupID, Type: telego.ChatTypeSupergroup}, Text: txt}
		blocked, err := svc.blockedLinks(context.Background(), msg, messageLinks(msg, msg.Text), "")
		if err != nil || !blocked {
			t.Fatalf("blocked link %q must be blocked", txt)
		}
	}
}
