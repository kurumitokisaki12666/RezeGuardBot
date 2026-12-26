package imgscan

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// RuleVersion MUST be bumped whenever QR/pHash/VLM decision rules change
// so stale cached verdicts automatically expire.
const RuleVersion = "v1"

// Cache stores image scan verdicts keyed by (RuleVersion, file_unique_id).
type Cache interface {
	Get(ctx context.Context, key string) (string, bool, error)
	Set(ctx context.Context, key, value string, ttl time.Duration) error
	Del(ctx context.Context, keys ...string) error
}

// CachedVerdict is persisted in Redis per Telegram file_unique_id.
type CachedVerdict struct {
	Matched bool   `json:"m"`
	Engine  string `json:"e"` // "qr", "phash", "vlm", "clean"
	Reason  string `json:"r,omitempty"`
	PHash   uint64 `json:"h,omitempty"`
}

func CacheKey(fileUniqueID string) string {
	return fmt.Sprintf("reze:imgscan:%s:%s", RuleVersion, fileUniqueID)
}

func LookupCache(ctx context.Context, c Cache, fileUniqueID string) (CachedVerdict, bool) {
	if c == nil || fileUniqueID == "" {
		return CachedVerdict{}, false
	}
	raw, ok, err := c.Get(ctx, CacheKey(fileUniqueID))
	if err != nil || !ok {
		return CachedVerdict{}, false
	}
	var v CachedVerdict
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return CachedVerdict{}, false
	}
	return v, true
}

func SaveCache(ctx context.Context, c Cache, fileUniqueID string, v CachedVerdict) {
	if c == nil || fileUniqueID == "" {
		return
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return
	}
	ttl := 24 * time.Hour
	if !v.Matched {
		ttl = 6 * time.Hour
	}
	_ = c.Set(ctx, CacheKey(fileUniqueID), string(raw), ttl)
}

func InvalidateCache(ctx context.Context, c Cache, fileUniqueID string) {
	if c == nil || fileUniqueID == "" {
		return
	}
	_ = c.Del(ctx, CacheKey(fileUniqueID))
}
