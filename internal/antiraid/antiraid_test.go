package antiraid

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestBurstAndSlowDripThresholds(t *testing.T) {
	if got := BurstThresholdForSize(80, 0); got != 5 {
		t.Fatalf("small group threshold expected 5, got %d", got)
	}
	if got := BurstThresholdForSize(500, 0); got != 10 {
		t.Fatalf("medium group threshold expected 10, got %d", got)
	}
	if got := BurstThresholdForSize(3000, 0); got != 20 {
		t.Fatalf("large group threshold expected 20, got %d", got)
	}
	if got := BurstThresholdForSize(80, 15); got != 15 {
		t.Fatalf("manual override expected 15, got %d", got)
	}

	det := &Detector{Windows: NewMemWindowStore()}
	cfg := DefaultConfig()
	base := time.Now().UnixMilli()

	// Small group (100 members): 6 joins in 60s triggers burst on the 5th.
	var fired bool
	for i := int64(1); i <= 6; i++ {
		tr, err := det.ObserveJoin(context.Background(), -1001, i, base+i*1000, 100, cfg, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		if tr.Fired && tr.Type == "burst" {
			fired = true
			break
		}
	}
	if !fired {
		t.Fatal("expected small group 6 joins/min to trigger burst raid")
	}

	// Slow-drip: 50 joins/1h with 60% failure ratio triggers slow_drip.
	det2 := &Detector{Windows: NewMemWindowStore()}
	cfg.BurstLimit = 50
	tr, err := det2.ObserveJoin(context.Background(), -1002, 100, base, 500, cfg, 50, 30)
	if err != nil || !tr.Fired || tr.Type != "slow_drip" {
		t.Fatalf("expected slow_drip trigger at 50 joins / 60%% fail, got %+v err=%v", tr, err)
	}
}

func TestControllerSlidingCapCooldownAndRateLimiter(t *testing.T) {
	now := time.Now()
	ctrl := NewController()
	ctrl.Now = func() time.Time { return now }

	inc, isNew := ctrl.Activate(-1001, "burst", 1800, 600, false)
	if !isNew || inc.EndsAt-inc.StartedAt != 1800 {
		t.Fatalf("unexpected initial incident: %+v isNew=%v", inc, isNew)
	}
	// Slide repeatedly in 20m steps past 6h -> capped at 6h from StartedAt.
	for i := 0; i < 18; i++ {
		now = now.Add(20 * time.Minute)
		inc, _ = ctrl.Activate(-1001, "burst", 1800, 600, false)
	}
	if inc.EndsAt != inc.StartedAt+int64(MaxEmergencyDuration.Seconds()) {
		t.Fatalf("expected sliding renewal capped at 6h, got %d", inc.EndsAt-inc.StartedAt)
	}

	// Limiter respects priority headroom and 429 retry_after backoff.
	lim := NewGroupLimiter()
	lim.Now = func() time.Time { return now }
	lowAllowed := 0
	for i := 0; i < 20; i++ {
		if lim.Allow(-1001, PriorityLow) {
			lowAllowed++
		}
	}
	if lowAllowed != TelegramGroupRateMax-8 {
		t.Fatalf("expected low priority capped at %d, got %d", TelegramGroupRateMax-8, lowAllowed)
	}
	// Urgent bans/cleanup still get reserved headroom.
	if !lim.Allow(-1001, PriorityUrgent) {
		t.Fatal("urgent priority must still be allowed when low priority exhausted")
	}
	lim.RecordRetryAfter(-1001, 30)
	if lim.Allow(-1001, PriorityNormal) {
		t.Fatal("normal priority must back off after 429 retry_after")
	}
	if !lim.Allow(-1001, PriorityUrgent) {
		t.Fatal("urgent priority must remain available during backoff")
	}
}

func TestDryRunFilterExemptions(t *testing.T) {
	recs := []JoinRecord{
		{UserID: 1, FirstName: "Admin", JoinedAt: 100, VerifyState: "pending"},
		{UserID: 2, FirstName: "Whitelisted", JoinedAt: 105, VerifyState: "expired"},
		{UserID: 3, FirstName: "RealChatter", JoinedAt: 110, VerifyState: "verified", MessagesCount: 3},
		{UserID: 4, FirstName: "RaiderA", JoinedAt: 115, VerifyState: "expired"},
		{UserID: 5, FirstName: "RaiderB", JoinedAt: 120, VerifyState: "pending"},
	}
	exempt := ExemptSet{
		Admins:    map[int64]bool{1: true},
		Whitelist: map[int64]bool{2: true},
	}
	cands := FilterCandidates(recs, exempt, 90, 150)
	if len(cands) != 2 || cands[0].UserID != 4 || cands[1].UserID != 5 {
		t.Fatalf("expected only raiders 4 & 5, got %+v", cands)
	}
	preview := FormatDryRunPreview(NewBatchID(-1001, time.Unix(200, 0)), cands, "kick")
	if !strings.Contains(preview, "2 人") || !strings.Contains(preview, "RaiderA") {
		t.Fatalf("unexpected dry-run preview: %s", preview)
	}
}
