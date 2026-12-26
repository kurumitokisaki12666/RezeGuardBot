package blacklist

import (
	"context"
	"time"
)

// Level represents the confidence tier returned by a single blacklist source.
type Level int

const (
	LevelUnknown Level = iota
	LevelClean
	LevelMedium
	LevelHigh
)

func (l Level) String() string {
	switch l {
	case LevelClean:
		return "clean"
	case LevelMedium:
		return "medium"
	case LevelHigh:
		return "high"
	default:
		return "unknown"
	}
}

// Decision represents the fused moderation action after combining all enabled sources.
type Decision int

const (
	DecisionAllow Decision = iota
	DecisionLogOnly
	DecisionStrictCaptcha
	DecisionBlock
)

func (d Decision) String() string {
	switch d {
	case DecisionAllow:
		return "allow"
	case DecisionLogOnly:
		return "log_only"
	case DecisionStrictCaptcha:
		return "strict_captcha"
	case DecisionBlock:
		return "block"
	default:
		return "allow"
	}
}

// LookupResult is the normalized result from a single blacklist provider.
type LookupResult struct {
	Source string
	Level  Level
	Reason string
	Err    error
}

// Provider defines the unified contract for external/local blacklist sources.
type Provider interface {
	Name() string
	Check(ctx context.Context, userID int64) LookupResult
}

// Policy controls which blacklist sources are enabled for a group and how medium-confidence hits are handled.
type Policy struct {
	CASEnabled   bool
	LOLSEnabled  bool
	GKYEnabled   bool
	MediumAction string // "strict_captcha" or "log_only"
}

// CheckResponse describes the aggregated verdict for a user joining a group.
type CheckResponse struct {
	Decision    Decision
	Confidence  string // "whitelist", "high", "medium", "clean", "unknown"
	Sources     []string
	Reason      string
	Whitelisted bool
	Results     []LookupResult
}

// Cache abstracts Redis caching for per-source blacklist verdicts.
type Cache interface {
	Get(ctx context.Context, key string) (string, bool, error)
	Set(ctx context.Context, key, value string, ttl time.Duration) error
	Del(ctx context.Context, keys ...string) error
}
