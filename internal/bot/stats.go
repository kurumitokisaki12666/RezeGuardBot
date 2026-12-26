package bot

import (
	"context"
	"fmt"
	"time"

	"github.com/kurumiZafkiel12/RezeGuardBot/internal/storage"
	"github.com/mymmrac/telego"
)

func todayUTC() string {
	return time.Now().UTC().Format("2006-01-02")
}

func (s *Service) recordStat(ctx context.Context, group int64, field string) {
	if s.Store == nil || group >= 0 {
		return
	}
	_ = s.Store.AddDailyStat(ctx, group, todayUTC(), field, 1)
}

// syncFederationBan propagates a ban to sibling groups sharing the same federation_id
// ONLY when the source group explicitly bound a federation_id AND enabled sync_ban.
func (s *Service) syncFederationBan(ctx context.Context, sourceGroup, userID, operator int64, reason string) int {
	if s.Store == nil || sourceGroup >= 0 {
		return 0
	}
	cfg, err := s.Store.FederationConfig(ctx, sourceGroup)
	if err != nil || cfg.FederationID == "" || !cfg.SyncBan {
		return 0
	}
	_ = s.Store.UpsertGlobalBan(ctx, userID, sourceGroup, operator, cfg.FederationID, reason)
	peers, err := s.Store.FederationPeers(ctx, cfg.FederationID, sourceGroup)
	if err != nil || len(peers) == 0 {
		return 0
	}
	synced := 0
	for _, peer := range peers {
		peerCfg, pErr := s.Store.FederationConfig(ctx, peer)
		if pErr != nil || !peerCfg.SyncBan || peerCfg.FederationID != cfg.FederationID {
			continue
		}
		if wl, _ := s.Store.IsBlacklistedWhitelisted(ctx, peer, userID); wl {
			continue
		}
		if s.API != nil {
			if err := s.API.BanChatMember(ctx, &telego.BanChatMemberParams{ChatID: chat(peer), UserID: userID}); err == nil {
				synced++
				_ = s.Store.AuditAction(ctx, peer, userID, "GO_FED_BAN_SYNC", fmt.Sprintf("fed=%s from=%d", cfg.FederationID, sourceGroup))
			}
		}
	}
	return synced
}

// syncFederationUnban marks globalban revoked and broadcasts unban to federation peers
// ONLY when the group explicitly enabled sync_unban.
func (s *Service) syncFederationUnban(ctx context.Context, sourceGroup, userID int64) int {
	if s.Store == nil || sourceGroup >= 0 {
		return 0
	}
	cfg, err := s.Store.FederationConfig(ctx, sourceGroup)
	if err != nil || cfg.FederationID == "" || !cfg.SyncUnban {
		return 0
	}
	_ = s.Store.RevokeGlobalBan(ctx, userID, cfg.FederationID)
	peers, err := s.Store.FederationPeers(ctx, cfg.FederationID, sourceGroup)
	if err != nil || len(peers) == 0 {
		return 0
	}
	reverted := 0
	for _, peer := range peers {
		peerCfg, pErr := s.Store.FederationConfig(ctx, peer)
		if pErr != nil || !peerCfg.SyncUnban || peerCfg.FederationID != cfg.FederationID {
			continue
		}
		if s.API != nil {
			if err := s.API.UnbanChatMember(ctx, &telego.UnbanChatMemberParams{ChatID: chat(peer), UserID: userID, OnlyIfBanned: true}); err == nil {
				reverted++
				_ = s.Store.AuditAction(ctx, peer, userID, "GO_FED_UNBAN_SYNC", fmt.Sprintf("fed=%s from=%d", cfg.FederationID, sourceGroup))
			}
		}
	}
	return reverted
}

// ComputeRates returns safe percentages for verification pass/timeout and false-positive proxy metrics.
func ComputeRates(st storage.DailyStats) (passRate, timeoutRate, appealRate, undoRate float64, totalBlocks int) {
	verifyTotal := st.VerifyPass + st.VerifyTimeout + st.VerifyRush
	if verifyTotal > 0 {
		passRate = float64(st.VerifyPass) * 100 / float64(verifyTotal)
		timeoutRate = float64(st.VerifyTimeout) * 100 / float64(verifyTotal)
	}
	totalBlocks = st.BlockAd + st.BlockLink + st.BlockBlacklist + st.BlockRaid + st.BlockImg + st.BlockProfile
	if totalBlocks > 0 {
		appealRate = float64(st.Appeals) * 100 / float64(totalBlocks)
		undoRate = float64(st.Revoked) * 100 / float64(totalBlocks)
	}
	return passRate, timeoutRate, appealRate, undoRate, totalBlocks
}

func formatStatsText(title string, days int, st storage.DailyStats) string {
	label := "24 小时"
	if days == 7 {
		label = "7 天"
	} else if days == 30 {
		label = "30 天"
	}
	passRate, timeoutRate, appealRate, undoRate, totalBlocks := ComputeRates(st)
	return fmt.Sprintf("<b>📊 蕾塞的值班账本（近 %s）· %s</b>\n\n"+
		"• 进门人数：<b>%d</b>\n"+
		"• 动态图验证：通过 <b>%.1f%%</b>（%d）· 超时 <b>%.1f%%</b>（%d）· 抢点拦下 <b>%d</b>\n"+
		"• 各防线拦截（总计 <b>%d</b>）：\n"+
		"  ├ 反混淆广告：<b>%d</b>\n"+
		"  ├ 风险外链：<b>%d</b>\n"+
		"  ├ 黑名单防线：<b>%d</b>\n"+
		"  ├ Anti-Raid：<b>%d</b>\n"+
		"  ├ 图片排雷：<b>%d</b>\n"+
		"  └ 资料安检：<b>%d</b>\n"+
		"• 误伤参考：申诉率 <b>%.1f%%</b>（%d）· 撤销率 <b>%.1f%%</b>（%d）",
		label, title, st.Joins,
		passRate, st.VerifyPass, timeoutRate, st.VerifyTimeout, st.VerifyRush,
		totalBlocks, st.BlockAd, st.BlockLink, st.BlockBlacklist, st.BlockRaid, st.BlockImg, st.BlockProfile,
		appealRate, st.Appeals, undoRate, st.Revoked)
}
