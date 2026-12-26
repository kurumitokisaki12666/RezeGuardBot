package bot

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"html"
	"strconv"
	"time"

	"github.com/kurumiZafkiel12/RezeGuardBot/internal/storage"
	"github.com/mymmrac/telego"
)

const (
	highChallenge      = 120 * time.Second
	highRestriction    = 10 * time.Minute
	manualVerifyWindow = 24 * time.Hour
)

func isPrivateChallenge(v storage.Verification) bool {
	return v.Mode == storage.ModeManualVerify || v.DeliveryMode == "private" || v.Entry > 0
}

func (s *Service) handleManualVerifyCommand(ctx context.Context, msg *telego.Message, args []string) error {
	group := msg.Chat.ID
	reply := func(t string) error { return s.sendText(ctx, group, t) }
	targetID, _ := moderationTarget(msg, args)
	if targetID == 0 {
		return s.sendTimed(ctx, &telego.SendMessageParams{
			ChatID: chat(group),
			Text:   missingTargetHint(args),
		}, 15, false)
	}
	if targetID == s.SelfID || targetID == msg.From.ID {
		return reply("不能对自己或 Bot 发起人工复核验证。")
	}
	current, err := s.member(ctx, group, targetID)
	if err != nil {
		return err
	}
	who := current.MemberUser()
	if who.IsBot {
		return reply("不能对 Bot 发起人工复核验证。")
	}
	if isGroupAdmin(current) {
		return reply("不能对本群管理员发起人工复核验证。")
	}
	if current.MemberStatus() != telego.MemberStatusMember {
		return reply("该成员当前不在正常发言状态（已受限制或已离群）。")
	}
	return s.startManualVerify(ctx, group, msg.From.ID, who)
}

func (s *Service) startManualVerify(ctx context.Context, group, actor int64, user telego.User) error {
	defer s.lock(group, user.ID)()
	capCfg, _ := s.Store.CaptchaConfig(ctx, group)
	if capCfg.MaxAttempts <= 0 {
		capCfg = storage.DefaultCaptchaConfig()
	}
	now := time.Now().Unix()
	dl := deadline(manualVerifyWindow)
	muteUntil := deadline(manualVerifyWindow + 5*time.Minute)
	v, began, err := s.Store.Begin(ctx, storage.Verification{
		Group: group, User: user.ID, Joined: now, Deadline: dl,
		MuteUntil: muteUntil, Mode: storage.ModeManualVerify, Name: user.FirstName,
		MaxAttempts: capCfg.MaxAttempts, MinClickMs: capCfg.MinClickMs, DeliveryMode: "private",
	})
	if err != nil {
		return err
	}
	if !began {
		return s.sendText(ctx, group, "该成员已有进行中的验证任务。")
	}
	if err := s.mute(ctx, group, user.ID, muteUntil, false); err != nil {
		s.Log.Warn("manual-verify restriction not confirmed", "group", group, "session", v.ID, "telegram_code", code(err))
		return s.Store.FinishVerification(ctx, v.ID, "cancelled")
	}
	mention := fmt.Sprintf(`<a href="tg://user?id=%d">%s</a>`, v.User, html.EscapeString(v.Name))
	sent, err := s.API.SendMessage(ctx, &telego.SendMessageParams{
		ChatID:    chat(v.Group),
		Text:      fmt.Sprintf("💣 %s，管理员要求你进行人工复核验证。\n验证通过前将暂停一切发言权限，请在 <b>24 小时内</b>点击下方按钮前往私聊完成动态图验证，超时将自动移出群组（仅本人有效）。", mention),
		ParseMode: telego.ModeHTML,
		ReplyMarkup: &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{
			{{Text: "🔐 前往私聊验证", URL: fmt.Sprintf("https://t.me/%s?start=verify_%d", s.Username, v.ID)}},
			{{Text: "👮 管理员直接通过", CallbackData: fmt.Sprintf("rva:%d", v.ID)}},
		}},
	})
	if err != nil || sent == nil || sent.MessageID == 0 {
		if current, lookupErr := s.member(ctx, group, user.ID); lookupErr == nil && ownsVerificationMute(v, current) {
			_ = s.mute(ctx, group, user.ID, 0, true)
		}
		_ = s.Store.FinishVerification(ctx, v.ID, "cancelled")
		return err
	}
	if err := s.Store.SaveEntry(ctx, v.ID, sent.MessageID); err != nil {
		return err
	}
	_ = s.Store.AuditAction(ctx, group, actor, "GO_MANUAL_VERIFY_START", fmt.Sprintf("user=%d session=%d", user.ID, v.ID))
	return nil
}

func (s *Service) timeoutManualVerify(ctx context.Context, v storage.Verification) error {
	s.revokeGridBatch(ctx, v.ID)
	cleanup := func() {
		if v.Entry > 0 {
			_ = s.API.DeleteMessage(ctx, &telego.DeleteMessageParams{ChatID: chat(v.Group), MessageID: v.Entry})
		}
		if v.Prompt > 0 {
			_ = s.API.DeleteMessage(ctx, &telego.DeleteMessageParams{ChatID: chat(v.User), MessageID: v.Prompt})
		}
	}
	current, err := s.member(ctx, v.Group, v.User)
	if err != nil {
		return err
	}
	inSession := current.MemberStatus() == telego.MemberStatusMember || owns(storage.Case{Kind: "mute", Until: v.MuteUntil}, current)
	if !inSession {
		if err := s.Store.FinishVerification(ctx, v.ID, "cancelled"); err != nil {
			return err
		}
		cleanup()
		return nil
	}
	if err := s.API.BanChatMember(ctx, &telego.BanChatMemberParams{ChatID: chat(v.Group), UserID: v.User, UntilDate: time.Now().Add(time.Minute).Unix()}); err != nil {
		s.Log.Warn("manual-verify timeout kick not confirmed", "group", v.Group, "session", v.ID, "telegram_code", code(err))
		return err
	}
	_ = s.API.UnbanChatMember(ctx, &telego.UnbanChatMemberParams{ChatID: chat(v.Group), UserID: v.User, OnlyIfBanned: true})
	final, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
	defer cancel()
	if err := s.Store.FinishVerification(final, v.ID, "expired"); err != nil {
		return err
	}
	cleanup()
	_ = s.Store.AuditAction(final, v.Group, v.User, "GO_MANUAL_VERIFY_KICK", fmt.Sprintf("24h 未验证自动移出 session=%d", v.ID))
	_ = s.sendText(final, v.Group, fmt.Sprintf("💣 %s 24 小时内未完成管理员人工复核验证，已自动移出群组。", v.Name))
	return nil
}

func (s *Service) sendPrivateJumpEntry(ctx context.Context, v storage.Verification) error {
	remaining := int(v.Deadline - time.Now().Unix())
	if remaining < 1 {
		remaining = 1
	}
	mention := fmt.Sprintf(`<a href="tg://user?id=%d">%s</a>`, v.User, html.EscapeString(v.Name))
	msg, err := s.API.SendMessage(ctx, &telego.SendMessageParams{
		ChatID:    chat(v.Group),
		Text:      fmt.Sprintf("💣 %s，欢迎～请在 %d 秒内点击下方按钮前往私聊完成动态图验证（仅本人有效，通过或超时后自动清理）。", mention, remaining),
		ParseMode: telego.ModeHTML,
		ReplyMarkup: &telego.InlineKeyboardMarkup{InlineKeyboard: [][]telego.InlineKeyboardButton{
			{{Text: "📩 前往私聊验证", URL: fmt.Sprintf("https://t.me/%s?start=verify_%d", s.Username, v.ID)}},
			{{Text: "👮 管理员直接通过", CallbackData: fmt.Sprintf("rva:%d", v.ID)}},
		}},
	})
	if err != nil {
		s.Log.Warn("private-jump verification entry failed", "group", v.Group, "session", v.ID, "telegram_code", code(err))
		return err
	}
	if msg == nil || msg.MessageID == 0 {
		return errors.New("group entry message was not confirmed")
	}
	return s.Store.SaveEntry(ctx, v.ID, msg.MessageID)
}

func (s *Service) openHigh(ctx context.Context, user int64, payload string) error {
	id, err := strconv.ParseInt(payload, 10, 64)
	if err != nil || id <= 0 {
		return s.sendText(ctx, user, "验证入口无效。")
	}
	v, err := s.Store.Verification(ctx, id)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && (v.User != user || !isPrivateChallenge(v))) {
		return s.sendText(ctx, user, "验证入口无效或不属于你。")
	}
	if err != nil {
		return err
	}
	defer s.lock(v.Group, v.User)()
	v, err = s.Store.Verification(ctx, id)
	if err != nil {
		return err
	}
	policy, err := s.Store.Group(ctx, v.Group)
	if err != nil {
		return err
	}
	modeAllowed := v.Mode == storage.ModeManualVerify || (policy.Verify && v.Mode == storage.ModeDynamicGrid)
	if !s.Config.AllowsGroup(strconv.FormatInt(v.Group, 10)) || !modeAllowed ||
		v.State != "pending" || time.Now().Unix() >= v.Deadline {
		return s.sendText(ctx, user, "验证窗口已关闭，请联系管理员。")
	}
	if v.Prompt != 0 {
		return s.sendText(ctx, user, "请使用当前私聊里的验证题。")
	}
	remaining := int(v.Deadline - time.Now().Unix())
	if remaining < 1 {
		remaining = 1
	}
	maxAttempts := v.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = 2
	}
	caption := fmt.Sprintf("💣 动态图入群验证（剩余约 %d 秒，共 %d 次机会）\n请看清动态图中显示的 6 位彩色字符，点选正确选项：", remaining, maxAttempts)
	if v.Mode == storage.ModeManualVerify {
		hours := remaining / 3600
		mins := (remaining % 3600) / 60
		caption = fmt.Sprintf("💣 管理员人工复核验证（剩余约 %d 小时 %d 分钟）\n请看清动态图中显示的 6 位彩色字符，通过后立即恢复群内发言：", hours, mins)
	}
	msg, sentAtMs, err := s.sendDynamicChallenge(ctx, v, user, caption, false)
	if err != nil {
		return err
	}
	if msg == nil || msg.MessageID == 0 {
		return errors.New("private challenge message was not confirmed")
	}
	return s.Store.SaveVerifySentAt(ctx, id, sentAtMs, msg.MessageID)
}
