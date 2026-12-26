package antiraid

import (
	"context"
	"fmt"
	"sync"
)

const (
	DefaultBurstWindowSec  = 60
	DefaultSlowHourlyLimit = 50
	DefaultSlowFailRatio   = 0.60
)

// Config holds per-group anti-raid detection and response settings.
type Config struct {
	Enabled         bool
	BurstLimit      int     // 0 means auto-select by group size; manual override 5-50
	BurstWindowSec  int     // default 60
	SlowHourlyLimit int     // default 50
	SlowFailRatio   float64 // default 0.60
	Action          string  // "restrict" (default), "kick", "temp_ban"
	DurationSec     int     // default 1800 (30m)
	CooldownSec     int     // default 600 (10m)
}

func DefaultConfig() Config {
	return Config{
		Enabled:         true,
		BurstLimit:      0,
		BurstWindowSec:  DefaultBurstWindowSec,
		SlowHourlyLimit: DefaultSlowHourlyLimit,
		SlowFailRatio:   DefaultSlowFailRatio,
		Action:          "restrict",
		DurationSec:     1800,
		CooldownSec:     600,
	}
}

// BurstThresholdForSize picks the default burst threshold tiered by group size:
// small (<200): 5/60s, medium (200-1000): 10/60s, large (>1000): 20/60s.
func BurstThresholdForSize(memberCount, override int) int {
	if override >= 5 && override <= 50 {
		return override
	}
	switch {
	case memberCount >= 1000:
		return 20
	case memberCount >= 200:
		return 10
	default:
		return 5
	}
}

// WindowStore tracks timestamps of join events in a sliding window.
type WindowStore interface {
	RecordJoinAndCount(ctx context.Context, key, member string, nowMs, windowMs int64) (int, error)
}

// MemWindowStore is a thread-safe in-memory sliding window store for tests or fallback.
type MemWindowStore struct {
	mu      sync.Mutex
	entries map[string][]memEvent
}

type memEvent struct {
	member string
	atMs   int64
}

func NewMemWindowStore() *MemWindowStore {
	return &MemWindowStore{entries: make(map[string][]memEvent)}
}

func (m *MemWindowStore) RecordJoinAndCount(_ context.Context, key, member string, nowMs, windowMs int64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cutoff := nowMs - windowMs
	old := m.entries[key]
	kept := make([]memEvent, 0, len(old)+1)
	seen := false
	for _, ev := range old {
		if ev.atMs > cutoff {
			kept = append(kept, ev)
			if ev.member == member {
				seen = true
			}
		}
	}
	if !seen {
		kept = append(kept, memEvent{member: member, atMs: nowMs})
	}
	m.entries[key] = kept
	return len(kept), nil
}

// Trigger describes whether an anti-raid threshold fired.
type Trigger struct {
	Fired     bool
	Type      string // "burst" or "slow_drip"
	Count     int
	FailRatio float64
}

// Detector evaluates burst and slow-drip join windows for a group.
type Detector struct {
	Windows WindowStore
}

// ObserveJoin records a join and checks burst + slow-drip triggers.
// slowFailCount and slowTotalCount come from recent 1h raid_join_log verification stats.
func (d *Detector) ObserveJoin(ctx context.Context, groupID, userID, nowMs int64, memberCount int, cfg Config, slowTotalCount, slowFailCount int) (Trigger, error) {
	if !cfg.Enabled || d == nil || d.Windows == nil {
		return Trigger{}, nil
	}
	windowSec := cfg.BurstWindowSec
	if windowSec <= 0 {
		windowSec = DefaultBurstWindowSec
	}
	burstKey := fmt.Sprintf("reze:raid:burst:%d", groupID)
	memberKey := fmt.Sprintf("%d:%d", userID, nowMs/1000)
	burstCount, err := d.Windows.RecordJoinAndCount(ctx, burstKey, memberKey, nowMs, int64(windowSec)*1000)
	if err != nil {
		return Trigger{}, err
	}
	threshold := BurstThresholdForSize(memberCount, cfg.BurstLimit)
	if burstCount >= threshold {
		return Trigger{Fired: true, Type: "burst", Count: burstCount}, nil
	}

	slowKey := fmt.Sprintf("reze:raid:slow:%d", groupID)
	slowCount, err := d.Windows.RecordJoinAndCount(ctx, slowKey, memberKey, nowMs, 3600*1000)
	if err != nil {
		return Trigger{}, err
	}
	if slowTotalCount > slowCount {
		slowCount = slowTotalCount
	}
	slowLimit := cfg.SlowHourlyLimit
	if slowLimit <= 0 {
		slowLimit = DefaultSlowHourlyLimit
	}
	failRatioThreshold := cfg.SlowFailRatio
	if failRatioThreshold <= 0 {
		failRatioThreshold = DefaultSlowFailRatio
	}
	var ratio float64
	if slowTotalCount > 0 {
		ratio = float64(slowFailCount) / float64(slowTotalCount)
	}
	if slowCount >= slowLimit && ratio >= failRatioThreshold {
		return Trigger{Fired: true, Type: "slow_drip", Count: slowCount, FailRatio: ratio}, nil
	}
	return Trigger{}, nil
}
