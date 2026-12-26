package bot

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/kurumiZafkiel12/RezeGuardBot/internal/antiraid"
	"github.com/kurumiZafkiel12/RezeGuardBot/internal/storage"
	"github.com/mymmrac/telego"
)

type raidBatchUndo struct {
	group   int64
	userIDs []int64
	caseIDs []int64
}

func (s *Service) raidController() *antiraid.Controller {
	s.raidOnce.Do(func() {
		if s.RaidCtrl == nil {
			s.RaidCtrl = antiraid.NewController()
		}
		if s.RaidLimiter == nil {
			s.RaidLimiter = antiraid.NewGroupLimiter()
		}
		if s.RaidDetector == nil {
			if ws, ok := s.Sessions.(antiraid.WindowStore); ok {
				s.RaidDetector = &antiraid.Detector{Windows: ws}
			} else {
				s.RaidDetector = &antiraid.Detector{Windows: antiraid.NewMemWindowStore()}
			}
		}
	})
	return s.RaidCtrl
}

func (s *Service) observeAntiRaidJoin(ctx context.Context, group, joined int64, user telego.User) (inEmergency bool, action string) {
	cfg, err := s.Store.AntiRaidConfig(ctx, group)
	if err != nil {
		cfg = storage.DefaultAntiRaidConfig()
	}
	if !cfg.Enabled {
		return false, ""
	}
	_ = s.Store.RecordJoinLog(ctx, storage.RaidJoinLog{
		GroupID: group, UserID: user.ID, FirstName: user.FirstName, JoinedAt: joined, VerifyState: "pending",
	})
	memberCount := 0
	if c, cErr := s.API.GetChatMemberCount(ctx, &telego.GetChatMemberCountParams{ChatID: chat(group)}); cErr == nil && c != nil && *c > 0 {
		memberCount = *c
	}
	total1h, failed1h, _ := s.Store.RecentJoinStats(ctx, group, time.Now().Unix()-3600)
	ctrl := s.raidController()
	tr, err := s.RaidDetector.ObserveJoin(ctx, group, user.ID, time.Now().UnixMilli(), memberCount, antiraid.Config{
		Enabled:         cfg.Enabled,
		BurstLimit:      cfg.BurstLimit,
		BurstWindowSec:  cfg.BurstWindowSec,
		SlowHourlyLimit: cfg.SlowHourlyLimit,
		SlowFailRatio:   cfg.SlowFailRatio,
		Action:          cfg.Action,
		DurationSec:     cfg.DurationSec,
		CooldownSec:     cfg.CooldownSec,
	}, total1h, failed1h)
	if err == nil && tr.Fired {
		inc, isNew := ctrl.Activate(group, tr.Type, cfg.DurationSec, cfg.CooldownSec, false)
		_ = s.Store.StartRaidIncident(ctx, group, tr.Type, inc.StartedAt, inc.EndsAt, 1)
		s.notifyAdminsRaidAggregated(ctx, group, inc, isNew)
		return true, cfg.Action
	}
	if _, active := ctrl.Active(group); active {
		return true, cfg.Action
	}
	return false, ""
}

func (s *Service) notifyAdminsRaidAggregated(ctx context.Context, group int64, inc antiraid.Incident, isNew bool) {
	ctrl := s.raidController()
	chatID, msgID, shouldSend := ctrl.ShouldEditAlert(group, antiraid.DefaultAlertWindow)
	if !shouldSend && !isNew {
		return
	}
	text := fmt.Sprintf("💣 闻到火药味了——短时间内涌入太多人，蕾塞先把门关上。\n\n• 群组：%d\n• 触发类型：%s\n• 累计影响：%d 人\n• 自动恢复：%s",
		group, inc.TriggerType, inc.Affected, time.Unix(inc.EndsAt, 0).UTC().Format("15:04:05 UTC"))
	if msgID > 0 && chatID != 0 {
		_, _ = s.API.EditMessageText(ctx, &telego.EditMessageTextParams{
			ChatID: chat(chatID), MessageID: msgID, Text: text,
		})
		return
	}
	admins, err := s.API.GetChatAdministrators(ctx, &telego.GetChatAdministratorsParams{ChatID: chat(group)})
	if err != nil {
		return
	}
	for _, adm := range admins {
		if adm.MemberStatus() != telego.MemberStatusCreator {
			continue
		}
		who := adm.MemberUser()
		sent, sErr := s.API.SendMessage(ctx, &telego.SendMessageParams{ChatID: chat(who.ID), Text: text})
		if sErr == nil && sent != nil {
			ctrl.RecordAlertMessage(group, who.ID, sent.MessageID)
		}
		break
	}
}

func (s *Service) buildRaidDryRun(ctx context.Context, group int64, action string) (batchID string, preview string, candidates []antiraid.JoinRecord, err error) {
	now := time.Now().Unix()
	logs, err := s.Store.ListJoinLogs(ctx, group, now-3600, now, 300)
	if err != nil {
		return "", "", nil, err
	}
	admins := map[int64]bool{}
	if list, aErr := s.API.GetChatAdministrators(ctx, &telego.GetChatAdministratorsParams{ChatID: chat(group)}); aErr == nil {
		for _, a := range list {
			admins[a.MemberUser().ID] = true
		}
	}
	wl := map[int64]bool{}
	recs := make([]antiraid.JoinRecord, 0, len(logs))
	for _, l := range logs {
		if ok, _ := s.Store.Trusted(ctx, group, l.UserID); ok {
			wl[l.UserID] = true
		} else if ok, _ := s.Store.IsBlacklistedWhitelisted(ctx, group, l.UserID); ok {
			wl[l.UserID] = true
		}
		recs = append(recs, antiraid.JoinRecord{
			ID: l.ID, GroupID: l.GroupID, UserID: l.UserID, FirstName: l.FirstName,
			JoinedAt: l.JoinedAt, VerifyState: l.VerifyState, MessagesCount: l.MessagesCount, HasAvatar: l.HasAvatar,
		})
	}
	candidates = antiraid.FilterCandidates(recs, antiraid.ExemptSet{Admins: admins, Whitelist: wl}, now-3600, now)
	batchID = antiraid.NewBatchID(group, time.Now())
	preview = antiraid.FormatDryRunPreview(batchID, candidates, action)
	return batchID, preview, candidates, nil
}

var raidUndoMu sync.Mutex
var raidUndoStore = map[string]raidBatchUndo{}

func (s *Service) executeRaidCleanup(ctx context.Context, group, actor int64, batchID, action string, candidates []antiraid.JoinRecord) int {
	done := 0
	var users []int64
	var cases []int64
	now := time.Now().Unix()
	for _, c := range candidates {
		kind := "ban"
		var until int64
		switch action {
		case "temp_ban":
			until = now + 3600
		case "kick":
			until = now + 60
		}
		sc := storage.Case{
			Group: group, User: c.UserID, Created: now, Until: until,
			Source: fmt.Sprintf("raidbatch:%s:%d", batchID, c.UserID),
			Kind: kind, Name: c.FirstName, Reason: "Anti-Raid 事后批量清理（批次 " + batchID + "）",
		}
		if err := s.applySanction(ctx, sc); err == nil {
			if action == "kick" {
				_ = s.API.UnbanChatMember(ctx, &telego.UnbanChatMemberParams{ChatID: chat(group), UserID: c.UserID, OnlyIfBanned: true})
			}
			users = append(users, c.UserID)
			if cid, lErr := s.Store.LatestCase(ctx, group, c.UserID); lErr == nil && cid > 0 {
				cases = append(cases, cid)
			}
			done++
		}
	}
	raidUndoMu.Lock()
	raidUndoStore[batchID] = raidBatchUndo{group: group, userIDs: users, caseIDs: cases}
	raidUndoMu.Unlock()
	_ = s.Store.AuditAction(ctx, group, actor, "GO_RAID_CLEANUP", fmt.Sprintf("batch=%s count=%d action=%s", batchID, done, action))
	return done
}

type sourcePrefixFinder interface {
	CasesBySourcePrefix(context.Context, int64, string) ([]storage.Case, error)
}

func (s *Service) undoRaidBatch(ctx context.Context, group, actor int64, batchID string) int {
	raidUndoMu.Lock()
	batch, ok := raidUndoStore[batchID]
	if ok && batch.group == group {
		delete(raidUndoStore, batchID)
	}
	raidUndoMu.Unlock()
	if !ok || batch.group != group {
		finder, hasDB := s.Store.(sourcePrefixFinder)
		if !hasDB {
			return 0
		}
		cases, err := finder.CasesBySourcePrefix(ctx, group, "raidbatch:"+batchID+":")
		if err != nil || len(cases) == 0 {
			return 0
		}
		batch = raidBatchUndo{group: group}
		seen := make(map[int64]bool, len(cases))
		for _, c := range cases {
			batch.caseIDs = append(batch.caseIDs, c.ID)
			if !seen[c.User] {
				seen[c.User] = true
				batch.userIDs = append(batch.userIDs, c.User)
			}
		}
	}
	reverted := 0
	for _, uid := range batch.userIDs {
		if err := s.API.UnbanChatMember(ctx, &telego.UnbanChatMemberParams{ChatID: chat(group), UserID: uid, OnlyIfBanned: true}); err == nil {
			reverted++
		}
	}
	for _, cid := range batch.caseIDs {
		if c, err := s.Store.Case(ctx, cid); err == nil {
			_ = s.Store.ResolveSanction(ctx, c, "revoked", "Anti-Raid 批次一键撤销 "+batchID)
		}
	}
	_ = s.Store.AuditAction(ctx, group, actor, "GO_RAID_BATCH_UNDO", fmt.Sprintf("batch=%s reverted=%d", batchID, reverted))
	return reverted
}
