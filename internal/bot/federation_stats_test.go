package bot

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/kurumiZafkiel12/RezeGuardBot/internal/storage"
)

type fakeFedStatsStore struct {
	storage.Repository
	mu      sync.Mutex
	feds    map[int64]storage.FederationConfig
	bans    map[int64]string // userID -> status
	revoked int
}

func (f *fakeFedStatsStore) FederationConfig(_ context.Context, group int64) (storage.FederationConfig, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.feds[group], nil
}
func (f *fakeFedStatsStore) FederationPeers(_ context.Context, fedID string, exclude int64) ([]int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []int64
	for gid, cfg := range f.feds {
		if gid != exclude && cfg.FederationID == fedID {
			out = append(out, gid)
		}
	}
	return out, nil
}
func (f *fakeFedStatsStore) UpsertGlobalBan(_ context.Context, userID, _, _ int64, _, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.bans[userID] = "active"
	return nil
}
func (f *fakeFedStatsStore) RevokeGlobalBan(_ context.Context, userID int64, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.bans[userID]; ok {
		f.bans[userID] = "revoked"
		f.revoked++
	}
	return nil
}
func (f *fakeFedStatsStore) IsBlacklistedWhitelisted(_ context.Context, _, _ int64) (bool, error) {
	return false, nil
}

func TestFederationBanAndUnbanClosedLoop(t *testing.T) {
	store := &fakeFedStatsStore{
		feds: map[int64]storage.FederationConfig{
			-1001: {GroupID: -1001, FederationID: "fed_alpha", SyncBan: true, SyncUnban: true},
			-1002: {GroupID: -1002, FederationID: "fed_alpha", SyncBan: true, SyncUnban: true},
			-1003: {GroupID: -1003, FederationID: "fed_other", SyncBan: true, SyncUnban: true},
		},
		bans: map[int64]string{},
	}
	svc := &Service{Store: store}

	// Group outside any enabled federation must NOT write globalban.
	svc.syncFederationBan(context.Background(), -1009, 555, 1, "spam")
	if _, ok := store.bans[555]; ok {
		t.Fatal("unbound group must not write globalban")
	}

	// Bound group A writes active globalban.
	svc.syncFederationBan(context.Background(), -1001, 666, 1, "spam")
	if store.bans[666] != "active" {
		t.Fatalf("expected globalban active, got %q", store.bans[666])
	}

	// Bound group A revokes -> marks globalban revoked (idempotent).
	svc.syncFederationUnban(context.Background(), -1001, 666)
	if store.bans[666] != "revoked" || store.revoked != 1 {
		t.Fatalf("expected globalban revoked once, got status=%q count=%d", store.bans[666], store.revoked)
	}
}

func TestComputeRatesAndStatsFormatting(t *testing.T) {
	st := storage.DailyStats{
		Joins:          100,
		VerifyPass:     80,
		VerifyTimeout:  15,
		VerifyRush:     5,
		BlockAd:        10,
		BlockLink:      5,
		BlockBlacklist: 2,
		BlockRaid:      1,
		BlockImg:       1,
		BlockProfile:   1,
		Appeals:        2,
		Revoked:        1,
	}
	pass, timeout, appeal, undo, total := ComputeRates(st)
	if pass != 80 || timeout != 15 || total != 20 || appeal != 10 || undo != 5 {
		t.Fatalf("unexpected rates: pass=%.1f timeout=%.1f appeal=%.1f undo=%.1f total=%d", pass, timeout, appeal, undo, total)
	}
	text := formatStatsText("TestGroup", 7, st)
	if !strings.Contains(text, "近 7 天") || !strings.Contains(text, "80.0%") || !strings.Contains(text, "5.0%") {
		t.Fatalf("unexpected stats card: %s", text)
	}
}
