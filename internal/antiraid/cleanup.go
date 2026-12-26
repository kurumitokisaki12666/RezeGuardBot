package antiraid

import (
	"fmt"
	"html"
	"strings"
	"time"
)

// JoinRecord is a candidate join record evaluated during post-raid cleanup.
type JoinRecord struct {
	ID            int64
	GroupID       int64
	UserID        int64
	FirstName     string
	JoinedAt      int64
	VerifyState   string
	MessagesCount int
	HasAvatar     bool
}

// ExemptSet lists users protected from batch raid cleanup.
type ExemptSet struct {
	Admins    map[int64]bool
	Whitelist map[int64]bool
}

// FilterCandidates returns join records within [startUnix, endUnix] excluding admins,
// whitelisted users, and members with normal conversation activity.
func FilterCandidates(records []JoinRecord, exempt ExemptSet, startUnix, endUnix int64) []JoinRecord {
	seen := make(map[int64]bool)
	var out []JoinRecord
	for _, r := range records {
		if r.JoinedAt < startUnix || r.JoinedAt > endUnix {
			continue
		}
		if seen[r.UserID] {
			continue
		}
		if exempt.Admins[r.UserID] || exempt.Whitelist[r.UserID] {
			continue
		}
		// Protect legitimate members who actually engaged in normal conversation.
		if r.MessagesCount > 0 && r.VerifyState == "verified" {
			continue
		}
		seen[r.UserID] = true
		out = append(out, r)
	}
	return out
}

// NewBatchID creates a unique, auditable batch identifier for one-click batch undo.
func NewBatchID(groupID int64, now time.Time) string {
	return fmt.Sprintf("raid_%d_%d", groupID, now.Unix())
}

// FormatDryRunPreview renders a Dry-Run preview with total count and up to 15 sample accounts.
func FormatDryRunPreview(batchID string, candidates []JoinRecord, action string) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("<b>💣 事后批量清理预览（Dry-Run）</b>\n批次：<code>%s</code>\n", html.EscapeString(batchID)))
	b.WriteString(fmt.Sprintf("预计处置人数：<b>%d 人</b>（动作：<b>%s</b>）\n", len(candidates), html.EscapeString(actionLabel(action))))
	b.WriteString("<i>放心，管理员、白名单以及通过验证并正常聊过天的老成员蕾塞都帮你划掉了。</i>\n\n")
	limit := len(candidates)
	if limit > 15 {
		limit = 15
	}
	for i := 0; i < limit; i++ {
		c := candidates[i]
		name := c.FirstName
		if name == "" {
			name = "未命名"
		}
		b.WriteString(fmt.Sprintf("• %s（<code>%d</code>）· %s\n", html.EscapeString(name), c.UserID, html.EscapeString(c.VerifyState)))
	}
	if len(candidates) > limit {
		b.WriteString(fmt.Sprintf("… 等共 %d 人\n", len(candidates)))
	}
	return b.String()
}

func actionLabel(action string) string {
	switch action {
	case "ban":
		return "永久封禁"
	case "temp_ban":
		return "临时封禁 1h"
	default:
		return "移出（Kick）"
	}
}
