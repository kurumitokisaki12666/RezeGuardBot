package blacklist

import (
	"context"
	"fmt"
	"strings"
	"time"
)

const (
	DefaultTotalTimeout = 2000 * time.Millisecond
	PositiveCacheTTL    = 12 * time.Hour
	NegativeCacheTTL    = 15 * time.Minute
)

// Fusion aggregates whitelist, local globalban, and external providers with
// a strict 2.0s total budget and fail-open semantics.
type Fusion struct {
	CAS          Provider
	LOLS         Provider
	GKY          Provider
	Cache        Cache
	TotalTimeout time.Duration
}

// Evaluate computes the fused blacklist decision for (groupID, userID).
// Priority 0: whitelist (overrides everything and skips all external lookups).
// High confidence: local globalban, CAS confirmed, LOLS scammers (LevelHigh), or >= 2 external sources hit.
// Medium confidence: single LOLS banlist or single GKY hit -> policy.MediumAction ("strict_captcha" or "log_only").
// Errors / timeouts / 401 / 429 / 5xx: fail-open (LevelUnknown -> DecisionAllow unless another source hit).
func (f *Fusion) Evaluate(ctx context.Context, groupID, userID int64, whitelisted, localGlobalBan bool, policy Policy) CheckResponse {
	if whitelisted {
		return CheckResponse{
			Decision:    DecisionAllow,
			Confidence:  "whitelist",
			Whitelisted: true,
			Reason:      "白名单豁免",
		}
	}

	budget := DefaultTotalTimeout
	if f != nil && f.TotalTimeout > 0 {
		budget = f.TotalTimeout
	}
	callCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()

	var providers []Provider
	if f != nil {
		if policy.CASEnabled && f.CAS != nil {
			providers = append(providers, f.CAS)
		}
		if policy.LOLSEnabled && f.LOLS != nil {
			providers = append(providers, f.LOLS)
		}
		if policy.GKYEnabled && f.GKY != nil {
			providers = append(providers, f.GKY)
		}
	}

	var results []LookupResult
	if len(providers) > 0 {
		resCh := make(chan LookupResult, len(providers))
		for _, p := range providers {
			go func(prov Provider) {
				resCh <- f.checkWithCache(callCtx, prov, userID)
			}(p)
		}
		received := 0
		for received < len(providers) {
			select {
			case r := <-resCh:
				results = append(results, r)
				received++
			case <-callCtx.Done():
				received = len(providers)
			}
		}
	}

	return Decide(localGlobalBan, policy, results)
}

func cacheKey(source string, userID int64) string {
	return fmt.Sprintf("reze:bl:%s:%d", source, userID)
}

func (f *Fusion) checkWithCache(ctx context.Context, p Provider, userID int64) LookupResult {
	name := p.Name()
	if f.Cache != nil && name != "lols" {
		if raw, ok, err := f.Cache.Get(ctx, cacheKey(name, userID)); err == nil && ok {
			switch raw {
			case "high":
				return LookupResult{Source: name, Level: LevelHigh, Reason: strings.ToUpper(name) + " 命中(缓存)"}
			case "medium":
				return LookupResult{Source: name, Level: LevelMedium, Reason: strings.ToUpper(name) + " 命中(缓存)"}
			case "clean":
				return LookupResult{Source: name, Level: LevelClean}
			}
		}
	}
	res := p.Check(ctx, userID)
	// Never cache LevelUnknown / errors as positive or negative.
	if f.Cache != nil && name != "lols" && res.Err == nil {
		switch res.Level {
		case LevelHigh:
			_ = f.Cache.Set(context.Background(), cacheKey(name, userID), "high", PositiveCacheTTL)
		case LevelMedium:
			_ = f.Cache.Set(context.Background(), cacheKey(name, userID), "medium", PositiveCacheTTL)
		case LevelClean:
			_ = f.Cache.Set(context.Background(), cacheKey(name, userID), "clean", NegativeCacheTTL)
		}
	}
	return res
}

// InvalidateUser removes cached positive/negative blacklist entries for userID.
func (f *Fusion) InvalidateUser(ctx context.Context, userID int64) error {
	if f == nil || f.Cache == nil {
		return nil
	}
	return f.Cache.Del(ctx, cacheKey("cas", userID), cacheKey("gky", userID), cacheKey("lols", userID))
}

// Decide applies the confidence-tier fusion rules to provider results.
func Decide(localGlobalBan bool, policy Policy, results []LookupResult) CheckResponse {
	var hitSources []string
	var reasons []string
	highHit := localGlobalBan
	if localGlobalBan {
		hitSources = append(hitSources, "globalban")
		reasons = append(reasons, "本地全局黑名单")
	}
	externalHits := 0
	allClean := !localGlobalBan && len(results) > 0
	for _, r := range results {
		switch r.Level {
		case LevelHigh:
			highHit = true
			externalHits++
			allClean = false
			hitSources = append(hitSources, r.Source)
			if r.Reason != "" {
				reasons = append(reasons, r.Reason)
			}
		case LevelMedium:
			externalHits++
			allClean = false
			hitSources = append(hitSources, r.Source)
			if r.Reason != "" {
				reasons = append(reasons, r.Reason)
			}
		case LevelUnknown:
			allClean = false
		}
	}
	if highHit || externalHits >= 2 {
		return CheckResponse{
			Decision:   DecisionBlock,
			Confidence: "high",
			Sources:    hitSources,
			Reason:     strings.Join(reasons, " / "),
			Results:    results,
		}
	}
	if externalHits == 1 {
		dec := DecisionStrictCaptcha
		if policy.MediumAction == "log_only" {
			dec = DecisionLogOnly
		}
		return CheckResponse{
			Decision:   dec,
			Confidence: "medium",
			Sources:    hitSources,
			Reason:     strings.Join(reasons, " / "),
			Results:    results,
		}
	}
	conf := "unknown"
	if allClean {
		conf = "clean"
	}
	return CheckResponse{
		Decision:   DecisionAllow,
		Confidence: conf,
		Results:    results,
	}
}
