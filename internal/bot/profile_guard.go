package bot

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/kurumiZafkiel12/RezeGuardBot/internal/imgscan"
	"github.com/kurumiZafkiel12/RezeGuardBot/internal/storage"
	"github.com/mymmrac/telego"
)

type profileVerdict struct {
	Hit    bool
	Action string // "warn_mute", "kick", "ban", "strict_captcha"
	Reason string
}

// checkProfileGuard inspects nickname, username, bio (5m Redis cached), and optionally
// avatar (zero-cost QR + pHash only; silent skip on error) across both normal joins and join requests.
func (s *Service) checkProfileGuard(ctx context.Context, group int64, user telego.User) profileVerdict {
	if s.Store == nil {
		return profileVerdict{}
	}
	if wl, err := s.Store.IsBlacklistedWhitelisted(ctx, group, user.ID); err == nil && wl {
		return profileVerdict{}
	}
	if tr, err := s.Store.Trusted(ctx, group, user.ID); err == nil && tr {
		return profileVerdict{}
	}
	cfg, err := s.Store.ProfileGuardConfig(ctx, group)
	if err != nil {
		cfg = storage.DefaultProfileGuardConfig()
	}
	if !cfg.CheckName && !cfg.CheckUsername && !cfg.CheckBio && !cfg.CheckAvatar {
		return profileVerdict{}
	}

	if cfg.CheckName {
		fullName := strings.TrimSpace(user.FirstName + " " + user.LastName)
		if matched, reason := detectProfileTextAd(fullName); matched {
			return profileVerdict{Hit: true, Action: cfg.Action, Reason: "昵称里藏了引线：" + reason}
		}
	}
	if cfg.CheckUsername && user.Username != "" {
		if matched, reason := detectProfileTextAd("@" + user.Username); matched {
			return profileVerdict{Hit: true, Action: cfg.Action, Reason: "用户名里藏了引线：" + reason}
		}
	}
	if cfg.CheckBio && s.API != nil {
		allowFetch := true
		if s.Sessions != nil {
			if ok, cErr := s.Sessions.Claim(ctx, fmt.Sprintf("reze:go:bio:%d:%d", group, user.ID), 5*time.Minute); cErr == nil {
				allowFetch = ok
			}
		}
		if allowFetch {
			callCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			chatInfo, cErr := s.API.GetChat(callCtx, &telego.GetChatParams{ChatID: chat(user.ID)})
			cancel()
			if cErr == nil && chatInfo != nil && chatInfo.Bio != "" {
				if matched, reason := detectProfileTextAd(chatInfo.Bio); matched {
					return profileVerdict{Hit: true, Action: cfg.Action, Reason: "简介里藏了引线：" + reason}
				}
				if act, rsn, aErr := s.Store.AdMatch(ctx, group, chatInfo.Bio, true); aErr == nil && act != "" {
					if rsn == "" {
						rsn = "命中简介黑名单"
					}
					return profileVerdict{Hit: true, Action: cfg.Action, Reason: "简介里藏了引线：" + rsn}
				}
			}
		}
	}
	if cfg.CheckAvatar && s.API != nil {
		if hit, reason := s.checkAvatarZeroCost(ctx, group, user.ID); hit {
			return profileVerdict{Hit: true, Action: cfg.Action, Reason: "头像里藏了引线：" + reason}
		}
	}
	return profileVerdict{}
}

func detectProfileTextAd(text string) (bool, string) {
	if strings.TrimSpace(text) == "" {
		return false, ""
	}
	if ok, reason := detectTextAd(text); ok {
		return true, reason
	}
	return false, ""
}

func (s *Service) checkAvatarZeroCost(ctx context.Context, group, userID int64) (bool, string) {
	callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	photos, err := s.API.GetUserProfilePhotos(callCtx, &telego.GetUserProfilePhotosParams{UserID: userID, Limit: 1})
	if err != nil || photos == nil || len(photos.Photos) == 0 || len(photos.Photos[0]) == 0 {
		return false, ""
	}
	// Pick smallest-sufficient avatar thumbnail to save bandwidth & CPU.
	sizes := photos.Photos[0]
	target := sizes[0]
	if len(sizes) > 1 && target.Width < 160 {
		target = sizes[1]
	}
	img, dErr := s.downloadTelegramImage(callCtx, target.FileID)
	if dErr != nil || img == nil {
		return false, ""
	}
	if h, hErr := imgscan.ComputePHash(img); hErr == nil {
		if known, kErr := s.Store.SpamImageHashes(callCtx, group, imgscan.PHashAlgoVer); kErr == nil && len(known) > 0 {
			entries := make([]imgscan.PHashEntry, 0, len(known))
			for _, k := range known {
				entries = append(entries, imgscan.PHashEntry{ID: k.ID, GroupID: k.GroupID, AlgoVer: k.AlgoVer, Hash: k.PHashU64})
			}
			if level, _, dist := imgscan.MatchPHash(h, entries); level == imgscan.PHashHit {
				return true, fmt.Sprintf("黑灰产头像指纹命中（pHash=%d）", dist)
			}
		}
	}
	for _, qr := range imgscan.DecodeQRCodes(img) {
		if ok, reason := s.evaluateImageText(callCtx, &telego.Message{Chat: telego.Chat{ID: group}}, qr); ok {
			return true, "头像二维码引流：" + reason
		}
	}
	return false, ""
}

func (s *Service) applyProfileVerdict(ctx context.Context, group int64, user telego.User, pv profileVerdict, joined int64) (handled bool, strict bool) {
	if !pv.Hit {
		return false, false
	}
	s.recordStat(ctx, group, "block_profile")
	if pv.Action == "strict_captcha" {
		_ = s.Store.AuditAction(ctx, group, user.ID, "GO_PROFILE_STRICT", pv.Reason)
		return false, true
	}
	now := time.Now().Unix()
	var sc storage.Case
	switch pv.Action {
	case "warn_mute":
		sc = storage.Case{
			Group: group, User: user.ID, Created: now, Until: now + 3600,
			Source: fmt.Sprintf("profile:%d:%d", user.ID, joined), Kind: "mute", Name: user.FirstName, Reason: pv.Reason,
		}
	case "kick":
		sc = storage.Case{
			Group: group, User: user.ID, Created: now, Until: now + 60,
			Source: fmt.Sprintf("profile:%d:%d", user.ID, joined), Kind: "ban", Name: user.FirstName, Reason: pv.Reason,
		}
	case "ban":
		sc = storage.Case{
			Group: group, User: user.ID, Created: now, Until: 0,
			Source: fmt.Sprintf("profile:%d:%d", user.ID, joined), Kind: "ban", Name: user.FirstName, Reason: pv.Reason,
		}
	default:
		return false, true
	}
	_ = s.applySanction(ctx, sc)
	if pv.Action == "kick" {
		_ = s.API.UnbanChatMember(ctx, &telego.UnbanChatMemberParams{ChatID: chat(group), UserID: user.ID, OnlyIfBanned: true})
	}
	return true, false
}

func (s *Service) exemptProfile30Days(ctx context.Context, group, user, operator int64) {
	if s.Store == nil {
		return
	}
	now := time.Now().Unix()
	_ = s.Store.AddBlacklistWhitelist(ctx, storage.BlacklistWhitelistEntry{
		GroupID: group, UserID: user, Reason: "资料层误杀撤销豁免 30 天",
		OperatorID: operator, ExpiresAt: now + 30*86400, CreatedAt: now,
	})
}
