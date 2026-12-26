package bot

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/kurumiZafkiel12/RezeGuardBot/internal/antiraid"
	"github.com/kurumiZafkiel12/RezeGuardBot/internal/config"
	"github.com/kurumiZafkiel12/RezeGuardBot/internal/storage"
	"github.com/mymmrac/telego"
)

type fakePanelHTMLStore struct {
	storage.Repository
}

func (fakePanelHTMLStore) Group(_ context.Context, _ int64) (storage.Group, error) {
	return storage.Group{Name: "测试群 <A&B>", Verify: true, Mode: storage.ModeDynamicGrid}, nil
}
func (fakePanelHTMLStore) Controls(_ context.Context, _ int64) (storage.Controls, error) {
	return storage.Controls{}, nil
}
func (fakePanelHTMLStore) ContentPolicy(_ context.Context, _ int64) (storage.ContentPolicy, error) {
	return storage.ContentPolicy{}, nil
}
func (fakePanelHTMLStore) Community(_ context.Context, _ int64) (storage.Community, error) {
	return storage.Community{}, nil
}
func (fakePanelHTMLStore) AdvancedGuard(_ context.Context, _ int64) (storage.AdvancedGuard, error) {
	return storage.AdvancedGuard{LinkAction: "delete", LinkBatchLimit: 5}, nil
}
func (fakePanelHTMLStore) DryRun(_ context.Context, _ int64) (bool, error) { return false, nil }
func (fakePanelHTMLStore) ReportEnabled(_ context.Context, _ int64) (bool, error) {
	return true, nil
}
func (fakePanelHTMLStore) LogChannel(_ context.Context, _ int64) (int64, error) { return 0, nil }
func (fakePanelHTMLStore) TextRules(_ context.Context, _ int64) (storage.TextRules, error) {
	return storage.TextRules{Rules: []storage.TextRule{{ID: 1, Kind: "kw", Value: "a<b&c"}}}, nil
}
func (fakePanelHTMLStore) PendingAppeals(_ context.Context, _ int64, _ int) ([]storage.Case, error) {
	return nil, nil
}
func (fakePanelHTMLStore) PendingReports(_ context.Context, _ int64, _ int) ([]storage.Report, error) {
	return nil, nil
}
func (fakePanelHTMLStore) PendingEntries(_ context.Context, _ int64, _ int) ([]storage.Entry, error) {
	return nil, nil
}
func (fakePanelHTMLStore) CaptchaConfig(_ context.Context, _ int64) (storage.CaptchaConfig, error) {
	return storage.DefaultCaptchaConfig(), nil
}
func (fakePanelHTMLStore) BlacklistPolicy(_ context.Context, _ int64) (storage.BlacklistPolicy, error) {
	return storage.BlacklistPolicy{LOLSEnabled: true, MediumAction: "strict_captcha"}, nil
}
func (fakePanelHTMLStore) AntiRaidConfig(_ context.Context, _ int64) (storage.AntiRaidConfig, error) {
	return storage.AntiRaidConfig{Enabled: true, Action: "restrict", SlowHourlyLimit: 50, SlowFailRatio: 0.6}, nil
}
func (fakePanelHTMLStore) ImgScanConfig(_ context.Context, _ int64) (storage.ImgScanConfig, error) {
	return storage.ImgScanConfig{Enabled: true, QREnabled: true, PHashEnabled: true, NewbieOnly: true, DailyVLMQuota: 100}, nil
}
func (fakePanelHTMLStore) ProfileGuardConfig(_ context.Context, _ int64) (storage.ProfileGuardConfig, error) {
	return storage.ProfileGuardConfig{CheckName: true, CheckUsername: true, CheckBio: true, Action: "strict_captcha"}, nil
}
func (fakePanelHTMLStore) FederationConfig(_ context.Context, _ int64) (storage.FederationConfig, error) {
	return storage.FederationConfig{FederationID: "fed_test_1"}, nil
}
func (fakePanelHTMLStore) QueryDailyStats(_ context.Context, _ int64, _ string) (storage.DailyStats, error) {
	return storage.DailyStats{Joins: 10, VerifyPass: 8, VerifyTimeout: 2, BlockImg: 1}, nil
}
func (fakePanelHTMLStore) UserCases(_ context.Context, _ int64, _ int) ([]storage.Case, error) {
	return []storage.Case{{ID: 1, Group: -1001, Kind: "mute", State: "open", Reason: "reason <x&y>"}}, nil
}

var (
	tgHTMLTagRe    = regexp.MustCompile(`</?(?:b|strong|i|em|u|ins|s|strike|del|code|pre|a(?:\s+href="[^"]*")?|blockquote|tg-spoiler)\s*>`)
	tgHTMLEntityRe = regexp.MustCompile(`&(?:lt|gt|amp|quot|#\d+|#x[0-9a-fA-F]+);`)
)

func assertValidTelegramHTML(t *testing.T, label, s string) {
	t.Helper()
	// Check tag balance for simple tags we emit.
	for _, tag := range []string{"b", "i", "code", "pre", "u", "s"} {
		opens := strings.Count(s, "<"+tag+">")
		closes := strings.Count(s, "</"+tag+">")
		if opens != closes {
			t.Errorf("%s: unbalanced <%s> tags (%d open vs %d close)\n%s", label, tag, opens, closes, s)
		}
	}
	stripped := tgHTMLEntityRe.ReplaceAllString(tgHTMLTagRe.ReplaceAllString(s, ""), "")
	if idx := strings.IndexAny(stripped, "<>&"); idx >= 0 {
		t.Errorf("%s: unescaped HTML metachar %q near %q\n%s", label, stripped[idx:idx+1], stripped[max(0, idx-12):min(len(stripped), idx+12)], s)
	}
}

func TestAllPanelPagesValidTelegramHTML(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/getChatMember") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"result": map[string]any{
					"status":                  "administrator",
					"can_restrict_members":    true,
					"can_delete_messages":     true,
					"can_invite_users":        true,
					"user":                    map[string]any{"id": 123456789, "first_name": "Reze"},
				},
			})
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
	}))
	defer srv.Close()
	api, err := telego.NewBot("123456789:ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghi", telego.WithAPIServer(srv.URL))
	if err != nil {
		t.Fatalf("new bot: %v", err)
	}
	svc := &Service{
		API:      api,
		Store:    fakePanelHTMLStore{},
		Config:   config.Config{},
		Log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		Username: "RezeGuardBot",
		SelfID:   123456789,
	}
	pages := []string{
		"home", "todo", "blacklist", "antiraid", "imgscan", "profile",
		"stats", "stats7", "stats30", "federation", "selfcheck",
		"verify", "guard", "spam", "content", "rules_list",
	}
	for _, p := range pages {
		text, _, err := svc.renderGroupPanel(context.Background(), -1001234567890, p)
		if err != nil {
			t.Fatalf("renderGroupPanel(%q) error: %v", p, err)
		}
		if text == "" {
			t.Fatalf("renderGroupPanel(%q) returned empty text", p)
		}
		assertValidTelegramHTML(t, "panel:"+p, text)
	}
	privHelp, _ := helpContent(true)
	pubHelp, _ := helpContent(false)
	assertValidTelegramHTML(t, "help:private", privHelp)
	assertValidTelegramHTML(t, "help:group", pubHelp)

	selfCheck, _, err := svc.renderMemberSelfCheck(context.Background(), 42)
	if err != nil {
		t.Fatalf("renderMemberSelfCheck: %v", err)
	}
	assertValidTelegramHTML(t, "selfcheck", selfCheck)

	dryRun := antiraid.FormatDryRunPreview("b<1>&2", []antiraid.JoinRecord{
		{UserID: 99, FirstName: "<script>&bot", VerifyState: "pending<x>"},
	}, "kick")
	assertValidTelegramHTML(t, "antiraid:dryrun", dryRun)
}

func TestPanelEditFailureSendsToastFallback(t *testing.T) {
	const groupID int64 = -1001234567890
	const adminID int64 = 42

	var mu sync.Mutex
	var gotText string
	var gotShowAlert bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		body, _ := io.ReadAll(r.Body)
		switch {
		case strings.HasSuffix(r.URL.Path, "/getChatMember"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"result": map[string]any{
					"status": "creator",
					"user":   map[string]any{"id": adminID, "first_name": "Owner"},
				},
			})
		case strings.HasSuffix(r.URL.Path, "/editMessageText"):
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: can't parse entities"}`))
		case strings.HasSuffix(r.URL.Path, "/answerCallbackQuery"):
			var req struct {
				Text      string `json:"text"`
				ShowAlert bool   `json:"show_alert"`
			}
			_ = json.Unmarshal(body, &req)
			mu.Lock()
			gotText = req.Text
			gotShowAlert = req.ShowAlert
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		default:
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		}
	}))
	defer srv.Close()

	api, err := telego.NewBot("123456789:ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghi", telego.WithAPIServer(srv.URL))
	if err != nil {
		t.Fatalf("new bot: %v", err)
	}
	svc := &Service{
		API:      api,
		Store:    fakePanelHTMLStore{},
		Config:   config.Config{},
		Log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		Username: "RezeGuardBot",
	}
	err = svc.panelCallback(context.Background(), &telego.CallbackQuery{
		ID:   "cb_err",
		Data: "pm:g:-1001234567890:imgscan",
		From: telego.User{ID: adminID},
		Message: &telego.Message{
			MessageID: 10,
			Chat:      telego.Chat{ID: adminID, Type: telego.ChatTypePrivate},
		},
	})
	if err != nil {
		t.Fatalf("panelCallback returned err: %v", err)
	}
	if gotText != "蕾塞这边卡了一下，再点一次试试" || gotShowAlert {
		t.Fatalf("expected fallback toast without alert, got text=%q show_alert=%v", gotText, gotShowAlert)
	}
}
