package bot

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/kurumiZafkiel12/RezeGuardBot/internal/blacklist"
	"github.com/kurumiZafkiel12/RezeGuardBot/internal/storage"
)

func (s *Service) screenBlacklist(ctx context.Context, group, user int64, localGlobalBan bool) blacklist.CheckResponse {
	whitelisted := false
	if s.Store != nil {
		if wl, err := s.Store.IsBlacklistedWhitelisted(ctx, group, user); err == nil && wl {
			whitelisted = true
		} else if tr, err := s.Store.Trusted(ctx, group, user); err == nil && tr {
			whitelisted = true
		}
	}
	if whitelisted {
		return blacklist.CheckResponse{
			Decision:    blacklist.DecisionAllow,
			Confidence:  "whitelist",
			Whitelisted: true,
			Reason:      "白名单豁免",
		}
	}

	pol := storage.BlacklistPolicy{
		LOLSEnabled:  true,
		MediumAction: "strict_captcha",
	}
	if s.Store != nil {
		if p, err := s.Store.BlacklistPolicy(ctx, group); err == nil {
			pol = p
		}
	}
	bp := blacklist.Policy{
		CASEnabled:   pol.CASEnabled,
		LOLSEnabled:  pol.LOLSEnabled,
		GKYEnabled:   pol.GKYEnabled,
		MediumAction: pol.MediumAction,
	}

	var resp blacklist.CheckResponse
	if s.Blacklist != nil {
		resp = s.Blacklist.Evaluate(ctx, group, user, false, localGlobalBan, bp)
	} else {
		var results []blacklist.LookupResult
		if bp.CASEnabled && s.CAS.URL != "" {
			if banned, err := s.CAS.check(ctx, user); err == nil {
				if banned {
					results = append(results, blacklist.LookupResult{Source: "cas", Level: blacklist.LevelHigh, Reason: "CAS 确诊反垃圾黑名单"})
				} else {
					results = append(results, blacklist.LookupResult{Source: "cas", Level: blacklist.LevelClean})
				}
			} else {
				// Fail-open on CAS errors.
				results = append(results, blacklist.LookupResult{Source: "cas", Level: blacklist.LevelUnknown, Err: err})
			}
		}
		resp = blacklist.Decide(localGlobalBan, bp, results)
	}

	if s.Store != nil {
		switch resp.Decision {
		case blacklist.DecisionLogOnly:
			_ = s.Store.AuditAction(ctx, group, user, "GO_BLACKLIST_LOG", fmt.Sprintf("sources=%s reason=%s", strings.Join(resp.Sources, ","), resp.Reason))
		case blacklist.DecisionStrictCaptcha:
			_ = s.Store.AuditAction(ctx, group, user, "GO_BLACKLIST_STRICT", fmt.Sprintf("sources=%s reason=%s", strings.Join(resp.Sources, ","), resp.Reason))
		}
	}
	return resp
}

func (s *Service) exemptFromBlacklist(ctx context.Context, group, user, operator int64, reason string) {
	if s.Store != nil {
		_ = s.Store.AddBlacklistWhitelist(ctx, storage.BlacklistWhitelistEntry{
			GroupID:    group,
			UserID:     user,
			Reason:     reason,
			OperatorID: operator,
			CreatedAt:  time.Now().Unix(),
		})
	}
	if s.Blacklist != nil {
		_ = s.Blacklist.InvalidateUser(ctx, user)
	}
}

func isBlacklistSanctionSource(source string) bool {
	return strings.HasPrefix(source, "bl:") || strings.HasPrefix(source, "entry-bl:")
}
