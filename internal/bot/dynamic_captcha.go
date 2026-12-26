package bot

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/kurumiZafkiel12/RezeGuardBot/internal/captcha"
	"github.com/kurumiZafkiel12/RezeGuardBot/internal/storage"
	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegoutil"
)

type activeGridBatch struct {
	nonce  string
	optIDs []string
}

func (s *Service) captchaTokenStore() captcha.TokenStore {
	if s.CaptchaTokens != nil {
		return s.CaptchaTokens
	}
	if ts, ok := s.Sessions.(captcha.TokenStore); ok {
		return ts
	}
	s.captchaMemOnce.Do(func() {
		s.captchaMem = captcha.NewMemTokenStore()
	})
	return s.captchaMem
}

func (s *Service) recordGridBatch(verifyID int64, nonce string, optIDs []string) {
	s.gridMu.Lock()
	defer s.gridMu.Unlock()
	if s.gridBatches == nil {
		s.gridBatches = make(map[int64]activeGridBatch)
	}
	s.gridBatches[verifyID] = activeGridBatch{nonce: nonce, optIDs: optIDs}
}

func (s *Service) revokeGridBatch(ctx context.Context, verifyID int64) {
	s.gridMu.Lock()
	batch, ok := s.gridBatches[verifyID]
	delete(s.gridBatches, verifyID)
	s.gridMu.Unlock()
	if ok {
		captcha.RevokeGridTokens(ctx, s.captchaTokenStore(), batch.nonce, batch.optIDs)
	}
}

func gridMarkup(options, callbacks []string, adminVerifyID int64) *telego.InlineKeyboardMarkup {
	rows := make([][]telego.InlineKeyboardButton, 0, 4)
	for i := 0; i < len(options); i += 3 {
		end := min(i+3, len(options))
		row := make([]telego.InlineKeyboardButton, 0, end-i)
		for j := i; j < end; j++ {
			row = append(row, telego.InlineKeyboardButton{Text: options[j], CallbackData: callbacks[j]})
		}
		rows = append(rows, row)
	}
	if adminVerifyID > 0 {
		rows = append(rows, []telego.InlineKeyboardButton{
			{Text: "👮 管理员直接通过", CallbackData: fmt.Sprintf("rva:%d", adminVerifyID)},
		})
	}
	return &telego.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func (s *Service) sendDynamicChallenge(ctx context.Context, v storage.Verification, targetChat int64, caption string, includeAdminBtn bool) (*telego.Message, int64, error) {
	ch, err := s.CaptchaPool.Acquire(ctx)
	if err != nil {
		return nil, 0, err
	}
	ttl := time.Until(time.Unix(v.Deadline, 0)) + 30*time.Second
	if ttl < 60*time.Second {
		ttl = 60 * time.Second
	}
	nonce, callbacks, optIDs, err := captcha.IssueGridTokens(ctx, s.captchaTokenStore(), targetChat, v.User, v.ID, ch.Options, ch.Answer, ttl)
	if err != nil {
		return nil, 0, err
	}
	adminID := int64(0)
	if includeAdminBtn && targetChat == v.Group {
		adminID = v.ID
	}
	markup := gridMarkup(ch.Options, callbacks, adminID)
	msg, err := s.API.SendAnimation(ctx, &telego.SendAnimationParams{
		ChatID:      chat(targetChat),
		Animation:   telegoutil.FileFromBytes(ch.GIF, "verify.gif"),
		Caption:     caption,
		ReplyMarkup: markup,
	})
	if err != nil {
		captcha.RevokeGridTokens(ctx, s.captchaTokenStore(), nonce, optIDs)
		return nil, 0, err
	}
	sentAtMs := time.Now().UnixMilli()
	s.recordGridBatch(v.ID, nonce, optIDs)
	return msg, sentAtMs, nil
}

func (s *Service) checkBudgetCooldown(ctx context.Context, group, user int64, name string, joined int64) (blocked bool, err error) {
	b, err := s.Store.VerifyBudget(ctx, group, user)
	if err != nil {
		return false, nil
	}
	now := time.Now().Unix()
	if b.CooldownUntil <= now {
		return false, nil
	}
	_ = s.API.BanChatMember(ctx, &telego.BanChatMemberParams{ChatID: chat(group), UserID: user, UntilDate: now + 60})
	_ = s.API.UnbanChatMember(ctx, &telego.UnbanChatMemberParams{ChatID: chat(group), UserID: user, OnlyIfBanned: true})
	_ = s.Store.AuditAction(ctx, group, user, "GO_VERIFY_BUDGET_KICK", fmt.Sprintf("24h 失败次数达上限 (%d) 冷却中", b.FailCount))
	_, _ = s.Store.Penalize(ctx, storage.Case{
		Group: group, User: user, Created: now, Until: now + 60,
		Source: fmt.Sprintf("vbudget:%d:%d", user, joined), Kind: "ban", Name: name,
		Reason: "24 小时内验证失败达上限，已移出并冷却 24 小时",
	}, 0, fmt.Sprintf("💣 %s 24 小时内验证失败太多次了，先移出群冷静 24 小时。", name))
	return true, nil
}

func (s *Service) handleDynamicGridCallback(ctx context.Context, q *telego.CallbackQuery) error {
	nonce, opt, ok := captcha.ParseCallbackData(q.Data)
	if !ok {
		return nil
	}
	store := s.captchaTokenStore()
	// Peek first so a third party clicking someone else's button NEVER consumes or mutates state.
	payload, found, err := captcha.PeekGridToken(ctx, store, nonce, opt)
	if err != nil {
		return err
	}
	if !found {
		return s.API.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
			CallbackQueryID: q.ID, Text: "这个验证按钮已失效，请看最新那张动态图。", ShowAlert: false,
		})
	}
	if q.From.ID != payload.UserID {
		return s.API.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
			CallbackQueryID: q.ID, Text: "该验证仅限本人操作", ShowAlert: true,
		})
	}
	// Now atomically consume to guarantee single-use anti-replay.
	consumed, found, err := captcha.ConsumeGridToken(ctx, store, nonce, opt)
	if err != nil {
		return err
	}
	if !found {
		return s.API.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
			CallbackQueryID: q.ID, Text: "验证按钮已失效或已更换，请查看最新题目。", ShowAlert: false,
		})
	}

	v, err := s.Store.Verification(ctx, consumed.VerifyID)
	if errors.Is(err, sql.ErrNoRows) {
		return s.API.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
			CallbackQueryID: q.ID, Text: "验证已失效。", ShowAlert: false,
		})
	}
	if err != nil {
		return err
	}
	defer s.lock(v.Group, v.User)()
	v, err = s.Store.Verification(ctx, consumed.VerifyID)
	if err != nil {
		return err
	}
	origin := v.Group
	if isPrivateChallenge(v) {
		origin = v.User
	}
	if q.Message == nil || q.Message.GetChat().ID != consumed.ChatID || q.Message.GetChat().ID != origin ||
		(v.Prompt > 0 && q.Message.GetMessageID() != v.Prompt) || !s.Config.AllowsGroup(strconv.FormatInt(v.Group, 10)) {
		return s.API.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
			CallbackQueryID: q.ID, Text: "验证已失效或不属于当前会话。", ShowAlert: false,
		})
	}
	if v.State == "releasing" {
		resp, rErr := s.finishVerificationRelease(ctx, v, origin)
		if rErr != nil {
			return rErr
		}
		return s.API.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
			CallbackQueryID: q.ID, Text: resp, ShowAlert: false,
		})
	}
	if v.State != "pending" || time.Now().Unix() >= v.Deadline {
		return s.API.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
			CallbackQueryID: q.ID, Text: "验证已过期。", ShowAlert: false,
		})
	}

	minClickMs := v.MinClickMs
	if minClickMs <= 0 {
		minClickMs = 600
	}
	maxAttempts := v.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = 2
	}
	isRush := v.SentAtMs > 0 && (time.Now().UnixMilli()-v.SentAtMs) < int64(minClickMs)
	if !isRush && consumed.IsCorrect {
		s.revokeGridBatch(ctx, v.ID)
		resp, rErr := s.beginVerificationRelease(ctx, v, origin)
		if rErr != nil {
			return rErr
		}
		return s.API.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
			CallbackQueryID: q.ID, Text: resp, ShowAlert: false,
		})
	}

	// Failure path: rush click OR wrong selection.
	s.revokeGridBatch(ctx, v.ID)
	nextAttempts := v.Attempts + 1
	cfg, _ := s.Store.CaptchaConfig(ctx, v.Group)
	budgetLimit := cfg.BudgetLimit
	if budgetLimit <= 0 {
		budgetLimit = 6
	}
	_, budgetExhausted, _ := s.Store.IncrementVerifyBudget(ctx, v.Group, v.User, time.Now().Unix(), budgetLimit)

	reason := "不对哦"
	if isRush {
		reason = fmt.Sprintf("点太快触发防抢点（%dms 内）", minClickMs)
		s.recordStat(ctx, v.Group, "verify_rush")
		_ = s.Store.AuditAction(ctx, v.Group, v.User, "GO_VERIFY_RUSH", reason)
	}

	if budgetExhausted || nextAttempts >= maxAttempts {
		_ = s.API.BanChatMember(ctx, &telego.BanChatMemberParams{ChatID: chat(v.Group), UserID: v.User, UntilDate: time.Now().Unix() + 60})
		_ = s.API.UnbanChatMember(ctx, &telego.UnbanChatMemberParams{ChatID: chat(v.Group), UserID: v.User, OnlyIfBanned: true})
		final, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
		defer cancel()
		penReason := fmt.Sprintf("动态图验证未通过（%s，%d/%d）", reason, nextAttempts, maxAttempts)
		if budgetExhausted {
			penReason = "24 小时内验证失败达上限，已移出并冷却 24 小时"
		}
		penalized, pErr := s.Store.Penalize(final, storage.Case{
			Group: v.Group, User: v.User, Created: time.Now().Unix(), Until: time.Now().Unix() + 60,
			Source: fmt.Sprintf("verify:%d", v.ID), Kind: "ban", Name: v.Name, Reason: penReason,
		}, v.ID, fmt.Sprintf("💣 %s %s。觉得蕾塞误伤了，点下面「申诉」告诉我。", v.Name, penReason))
		if pErr == nil {
			s.notifyAdminsOfSanction(final, penalized, "")
		}
		_ = s.Store.UpdateJoinLogVerify(final, v.Group, v.User, "failed")
		if v.Prompt > 0 {
			_ = s.API.DeleteMessage(ctx, &telego.DeleteMessageParams{ChatID: chat(origin), MessageID: v.Prompt})
		}
		if v.Entry > 0 {
			_ = s.API.DeleteMessage(ctx, &telego.DeleteMessageParams{ChatID: chat(v.Group), MessageID: v.Entry})
		}
		return s.API.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
			CallbackQueryID: q.ID, Text: reason + "，这次验证机会用完了。", ShowAlert: false,
		})
	}

	// Rotate to a brand new animated GIF + 9 options immediately.
	if v.Prompt > 0 {
		_ = s.API.DeleteMessage(ctx, &telego.DeleteMessageParams{ChatID: chat(origin), MessageID: v.Prompt})
	}
	remaining := int(v.Deadline - time.Now().Unix())
	if remaining < 1 {
		remaining = 1
	}
	caption := fmt.Sprintf("💣 %s，%s，再看清一点（剩余 %d/%d 次机会，约 %d 秒）\n认准 6 位彩色字符后再点：",
		v.Name, reason, maxAttempts-nextAttempts, maxAttempts, remaining)
	msg, sentAtMs, sErr := s.sendDynamicChallenge(ctx, v, origin, caption, origin == v.Group)
	if sErr == nil && msg != nil {
		_ = s.Store.RecordVerifyAttempt(ctx, v.ID, nextAttempts, sentAtMs, msg.MessageID)
	}
	return s.API.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
		CallbackQueryID: q.ID, Text: reason + "，已换上新动态图，再看清一点，机会不多了。", ShowAlert: false,
	})
}

// ReissueMigratedVerifications runs once at startup after v0.3.2 migration:
// cancels legacy non-dynamic_grid pending sessions, deletes old cards, and issues fresh dynamic grid cards.
func (s *Service) ReissueMigratedVerifications(ctx context.Context) {
	legacy, err := s.Store.PendingLegacyVerifications(ctx)
	if err != nil || len(legacy) == 0 {
		return
	}
	for _, v := range legacy {
		origin := v.Group
		// Legacy pre-v0.3.2 DM prompt cleanup only; highDefense mode itself is removed.
		if v.Entry > 0 || v.Mode == "highDefense" {
			origin = v.User
		}
		if v.Prompt > 0 {
			_ = s.API.DeleteMessage(ctx, &telego.DeleteMessageParams{ChatID: chat(origin), MessageID: v.Prompt})
		}
		if v.Entry > 0 {
			_ = s.API.DeleteMessage(ctx, &telego.DeleteMessageParams{ChatID: chat(v.Group), MessageID: v.Entry})
		}
		_ = s.Store.FinishVerification(ctx, v.ID, "migrated_cancelled")
		member, mErr := s.member(ctx, v.Group, v.User)
		if mErr != nil || (member.MemberStatus() != telego.MemberStatusMember && !ownsVerificationMute(v, member)) {
			continue
		}
		_ = s.join(ctx, v.Group, time.Now().Unix(), member.MemberUser())
	}
}
