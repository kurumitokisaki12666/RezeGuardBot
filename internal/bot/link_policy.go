package bot

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/mymmrac/telego"
)

const highRiskLinkWindow = 10 * time.Minute

type linkWarnStore interface {
	AddLinkWarn(ctx context.Context, group, user int64) (int, error)
}

func linkActionLabel(action string) string {
	switch action {
	case "mute_10m":
		return "删+禁言10分钟"
	case "mute_1h":
		return "删+禁言1小时"
	default:
		return "删+提醒"
	}
}

func hasHighRiskLink(links []string) bool {
	for _, l := range links {
		if isRiskyOrInviteURL(l) {
			return true
		}
	}
	return false
}

// recordHighRiskLink tracks high-risk links per (group, user) over a 10-minute sliding window.
// When the returned count reaches the group's LinkBatchLimit, callers escalate to the full ladder.
func (s *Service) recordHighRiskLink(group, user int64, now time.Time) int {
	key := fmt.Sprintf("%d:%d", group, user)
	cutoff := now.Add(-highRiskLinkWindow)
	s.linkBatchMu.Lock()
	defer s.linkBatchMu.Unlock()
	if s.linkBatchHits == nil {
		s.linkBatchHits = make(map[string][]time.Time)
	}
	if len(s.linkBatchHits) > 1024 {
		for k, times := range s.linkBatchHits {
			var kept []time.Time
			for _, ts := range times {
				if ts.After(cutoff) {
					kept = append(kept, ts)
				}
			}
			if len(kept) == 0 {
				delete(s.linkBatchHits, k)
			} else {
				s.linkBatchHits[k] = kept
			}
		}
	}
	var kept []time.Time
	for _, ts := range s.linkBatchHits[key] {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	kept = append(kept, now)
	s.linkBatchHits[key] = kept
	return len(kept)
}

func (s *Service) clearHighRiskLinks(group, user int64) {
	key := fmt.Sprintf("%d:%d", group, user)
	s.linkBatchMu.Lock()
	delete(s.linkBatchHits, key)
	s.linkBatchMu.Unlock()
}

// handlePureLink enforces link-only violations (no ad copy / matrix / blacklist hit).
// Pure links NEVER ban, NEVER kick, and NEVER increment the ban warning ladder;
// only batch high-risk links (>= LinkBatchLimit within 10 minutes) escalate.
func (s *Service) handlePureLink(ctx context.Context, msg *telego.Message, action, reason string, links []string) error {
	if err := s.API.DeleteMessage(ctx, &telego.DeleteMessageParams{ChatID: chat(msg.Chat.ID), MessageID: msg.MessageID}); err != nil {
		return err
	}
	if err := s.Store.AuditAction(ctx, msg.Chat.ID, msg.From.ID, action, reason); err != nil {
		return err
	}
	s.recordStat(ctx, msg.Chat.ID, "block_link")

	name := "成员"
	if msg.From != nil && strings.TrimSpace(msg.From.FirstName) != "" {
		name = msg.From.FirstName
	}
	snippet := messageSnippet(msg)

	guard, err := s.Store.AdvancedGuard(ctx, msg.Chat.ID)
	if err != nil {
		guard.LinkAction = "delete"
		guard.LinkBatchLimit = 5
	}
	if guard.LinkAction != "delete" && guard.LinkAction != "mute_10m" && guard.LinkAction != "mute_1h" {
		guard.LinkAction = "delete"
	}
	if guard.LinkBatchLimit < 2 || guard.LinkBatchLimit > 30 {
		guard.LinkBatchLimit = 5
	}

	// Escalate ONLY when the same user spams high-risk links in bulk within 10 minutes.
	if msg.From != nil && hasHighRiskLink(links) {
		hits := s.recordHighRiskLink(msg.Chat.ID, msg.From.ID, time.Now())
		if hits >= guard.LinkBatchLimit {
			s.clearHighRiskLinks(msg.Chat.ID, msg.From.ID)
			batchReason := fmt.Sprintf("10 分钟内连续发送 %d 条高危/拉人链（升级处置）", hits)
			_ = s.Store.AuditAction(ctx, msg.Chat.ID, msg.From.ID, "GO_LINK_BATCH_ESCALATE", batchReason)
			if count, wErr := s.Store.AddWarn(ctx, msg.Chat.ID, msg.From.ID); wErr == nil {
				if guard.WarnLimit < 2 {
					guard.WarnLimit = 3
				}
				if count >= guard.WarnLimit {
					var until int64
					if guard.WarnAction == "mute" {
						until = time.Now().Add(time.Hour).Unix()
					}
					fullReason := fmt.Sprintf("%s（警告满 %d/%d）", batchReason, count, guard.WarnLimit)
					if sErr := s.applyMessageSanction(ctx, msg, guard.WarnAction, until, fullReason); sErr == nil {
						_ = s.Store.ResetWarn(ctx, msg.Chat.ID, msg.From.ID)
						return nil
					}
				}
				warnTag := fmt.Sprintf(" · 警告 %d/%d", count, guard.WarnLimit)
				_ = s.sendTimed(ctx, &telego.SendMessageParams{
					ChatID: chat(msg.Chat.ID),
					Text:   fmt.Sprintf("💣 %s，%s%s。", name, batchReason, warnTag),
				}, 15, false)
				s.notifyAdminsOfDelete(ctx, msg.Chat.ID, msg.From.ID, name, batchReason, warnTag, snippet)
				return nil
			}
		}
	}

	// Pure link path: separate link warning counter, capped at mute, never bans or kicks.
	linkCount := 1
	if lws, ok := s.Store.(linkWarnStore); ok && msg.From != nil {
		if n, wErr := lws.AddLinkWarn(ctx, msg.Chat.ID, msg.From.ID); wErr == nil && n > 0 {
			linkCount = n
		}
	}
	linkTag := fmt.Sprintf(" · 链接提醒第 %d 次", linkCount)

	switch guard.LinkAction {
	case "mute_10m":
		muteReason := fmt.Sprintf("%s（纯链接禁言 10 分钟%s）", reason, linkTag)
		return s.applyMessageSanction(ctx, msg, "mute", time.Now().Add(10*time.Minute).Unix(), muteReason)
	case "mute_1h":
		muteReason := fmt.Sprintf("%s（纯链接禁言 1 小时%s）", reason, linkTag)
		return s.applyMessageSanction(ctx, msg, "mute", time.Now().Add(time.Hour).Unix(), muteReason)
	default:
		_ = s.sendTimed(ctx, &telego.SendMessageParams{
			ChatID: chat(msg.Chat.ID),
			Text:   fmt.Sprintf("💣 %s，这条带了外链（%s），蕾塞先拆掉了（纯链接不封禁、不计封禁警告%s）。", name, reason, linkTag),
		}, 15, false)
		if msg.From != nil {
			s.notifyAdminsOfDelete(ctx, msg.Chat.ID, msg.From.ID, name, reason+"（纯链接不计封禁警告）", linkTag, snippet)
		}
		return nil
	}
}
