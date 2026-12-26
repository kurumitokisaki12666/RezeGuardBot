package antiraid

import (
	"sync"
	"time"
)

const (
	MaxEmergencyDuration = 6 * time.Hour
	DefaultAlertWindow   = 45 * time.Second
	TelegramGroupRateMax = 20 // Telegram per-group 20 msg/min ceiling
)

type Priority int

const (
	PriorityLow    Priority = 0 // new verification cards (may degrade to silent private jump)
	PriorityNormal Priority = 1 // moderation notices
	PriorityUrgent Priority = 2 // bans, kicks, cleanup actions
)

// Incident tracks active emergency state, sliding renewal cap, cooldown, and aggregated admin alert message.
type Incident struct {
	GroupID      int64
	TriggerType  string // "burst", "slow_drip", "matrix", "manual"
	StartedAt    int64
	EndsAt       int64
	CooldownEnds int64
	Affected     int
	AlertChatID  int64
	AlertMsgID   int
	LastAlertAt  int64
}

// Controller manages per-group emergency state transitions and alert coalescing.
type Controller struct {
	mu        sync.Mutex
	incidents map[int64]*Incident
	Now       func() time.Time
}

func NewController() *Controller {
	return &Controller{incidents: make(map[int64]*Incident), Now: time.Now}
}

func (c *Controller) now() int64 {
	if c.Now != nil {
		return c.Now().Unix()
	}
	return time.Now().Unix()
}

// Activate starts or slides-extends an emergency incident capped at 6 hours.
// Returns (incident, isNew, errState). Respects post-incident cooldown unless manual.
func (c *Controller) Activate(groupID int64, triggerType string, durationSec, cooldownSec int, manual bool) (Incident, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if durationSec <= 0 {
		durationSec = 1800
	}
	if cooldownSec <= 0 {
		cooldownSec = 600
	}
	inc, exists := c.incidents[groupID]
	if exists && now < inc.EndsAt {
		// Sliding renewal capped at 6h from StartedAt.
		capEnd := inc.StartedAt + int64(MaxEmergencyDuration.Seconds())
		nextEnd := now + int64(durationSec)
		if nextEnd > capEnd {
			nextEnd = capEnd
		}
		if nextEnd > inc.EndsAt {
			inc.EndsAt = nextEnd
			inc.CooldownEnds = nextEnd + int64(cooldownSec)
		}
		inc.Affected++
		return *inc, false
	}
	if exists && !manual && now < inc.CooldownEnds {
		return *inc, false
	}
	inc = &Incident{
		GroupID:      groupID,
		TriggerType:  triggerType,
		StartedAt:    now,
		EndsAt:       now + int64(durationSec),
		CooldownEnds: now + int64(durationSec) + int64(cooldownSec),
		Affected:     1,
	}
	c.incidents[groupID] = inc
	return *inc, true
}

// Active returns the current active incident if any.
func (c *Controller) Active(groupID int64) (Incident, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	inc, ok := c.incidents[groupID]
	if !ok || c.now() >= inc.EndsAt {
		return Incident{}, false
	}
	return *inc, true
}

// Clear ends an active incident immediately.
func (c *Controller) Clear(groupID int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.incidents, groupID)
}

// ShouldEditAlert reports whether an existing aggregated admin alert should be updated
// rather than sending a new message (throttled to ~45s intervals).
func (c *Controller) ShouldEditAlert(groupID int64, window time.Duration) (chatID int64, msgID int, shouldSend bool) {
	if window <= 0 {
		window = DefaultAlertWindow
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	inc, ok := c.incidents[groupID]
	if !ok {
		return 0, 0, false
	}
	now := c.now()
	if inc.AlertMsgID > 0 && now-inc.LastAlertAt < int64(window.Seconds()) {
		return inc.AlertChatID, inc.AlertMsgID, false
	}
	inc.LastAlertAt = now
	return inc.AlertChatID, inc.AlertMsgID, true
}

func (c *Controller) RecordAlertMessage(groupID, chatID int64, msgID int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if inc, ok := c.incidents[groupID]; ok {
		inc.AlertChatID = chatID
		inc.AlertMsgID = msgID
		inc.LastAlertAt = c.now()
	}
}

// GroupLimiter enforces Telegram's 20 msg/min per-group rate ceiling with priority
// reservation and 429 retry_after backoff.
type GroupLimiter struct {
	mu      sync.Mutex
	buckets map[int64]*groupBucket
	Now     func() time.Time
}

type groupBucket struct {
	sentMs       []int64
	backoffUntil int64
}

func NewGroupLimiter() *GroupLimiter {
	return &GroupLimiter{buckets: make(map[int64]*groupBucket), Now: time.Now}
}

func (l *GroupLimiter) nowMs() int64 {
	if l.Now != nil {
		return l.Now().UnixMilli()
	}
	return time.Now().UnixMilli()
}

// RecordRetryAfter pauses non-urgent traffic for retryAfterSec after a Telegram 429 response.
func (l *GroupLimiter) RecordRetryAfter(groupID int64, retryAfterSec int) {
	if retryAfterSec <= 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.bucket(groupID)
	until := l.nowMs() + int64(retryAfterSec)*1000
	if until > b.backoffUntil {
		b.backoffUntil = until
	}
}

func (l *GroupLimiter) bucket(groupID int64) *groupBucket {
	b, ok := l.buckets[groupID]
	if !ok {
		b = &groupBucket{}
		l.buckets[groupID] = b
	}
	return b
}

// Allow checks whether an action at the given priority may send a group message right now.
// Urgent cleanup/ban reserves the final 5 slots/min so raids cannot starve enforcement.
func (l *GroupLimiter) Allow(groupID int64, prio Priority) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.nowMs()
	b := l.bucket(groupID)
	if now < b.backoffUntil && prio < PriorityUrgent {
		return false
	}
	cutoff := now - 60_000
	kept := b.sentMs[:0]
	for _, ts := range b.sentMs {
		if ts > cutoff {
			kept = append(kept, ts)
		}
	}
	b.sentMs = kept
	limit := TelegramGroupRateMax
	switch prio {
	case PriorityLow:
		limit = TelegramGroupRateMax - 8 // leave headroom for moderation & bans
	case PriorityNormal:
		limit = TelegramGroupRateMax - 4
	}
	if len(b.sentMs) >= limit {
		return false
	}
	b.sentMs = append(b.sentMs, now)
	return true
}
