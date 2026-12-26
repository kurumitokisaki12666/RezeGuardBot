package bot

import (
	"context"
	"strings"
	"time"

	"github.com/kurumiZafkiel12/RezeGuardBot/internal/captcha"
	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegoutil"
)

type previewSession struct {
	expires  time.Time
	message  int
	nonce    string
	answer   string
	sentAtMs int64
	optIDs   []string
}

func (s *Service) previewMenu(ctx context.Context, user int64) error {
	return s.previewQuestion(ctx, user)
}

func (s *Service) previewCallback(ctx context.Context, q *telego.CallbackQuery) error {
	if q.Message == nil || q.Message.GetChat().Type != telego.ChatTypePrivate || q.Message.GetChat().ID != q.From.ID {
		return nil
	}
	op := strings.TrimPrefix(q.Data, "pv:")
	answer := "请使用最新的预览题。"
	var err error
	switch op {
	case "menu", "dynamic":
		err = s.previewQuestion(ctx, q.From.ID)
		answer = "已生成动态九宫格预览题。"
	default:
		nonce, value, ok := strings.Cut(op, ":")
		if ok {
			answer = s.previewAnswer(q.From.ID, q.Message.GetMessageID(), nonce, value)
		}
	}
	if err != nil {
		return err
	}
	return s.API.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{CallbackQueryID: q.ID, Text: answer, ShowAlert: false})
}

func (s *Service) previewQuestion(ctx context.Context, user int64) error {
	ch, err := s.CaptchaPool.Acquire(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	p := previewSession{
		expires: now.Add(2 * time.Minute),
		answer:  ch.Answer,
		nonce:   strings.ReplaceAll(time.Now().Format("150405.000"), ".", ""),
	}
	if len(p.nonce) > 8 {
		p.nonce = p.nonce[len(p.nonce)-8:]
	}
	rows := make([][]telego.InlineKeyboardButton, 0, 3)
	for i := 0; i < len(ch.Options); i += 3 {
		end := min(i+3, len(ch.Options))
		row := make([]telego.InlineKeyboardButton, 0, end-i)
		for j := i; j < end; j++ {
			opt := ch.Options[j]
			tag := "0"
			if opt == ch.Answer {
				tag = "ok"
			}
			row = append(row, telego.InlineKeyboardButton{
				Text:         opt,
				CallbackData: "pv:" + p.nonce + ":" + tag + string(byte('a'+j)),
			})
		}
		rows = append(rows, row)
	}
	msg, err := s.API.SendAnimation(ctx, &telego.SendAnimationParams{
		ChatID:      chat(user),
		Animation:   telegoutil.FileFromBytes(ch.GIF, "preview.gif"),
		Caption:     "🧪 预览 · 六字符彩色动态图 + 3×3 九宫格\n请在 120 秒内看清 6 位字符后点选（600ms 内抢点计失败，放心试手）：",
		ReplyMarkup: &telego.InlineKeyboardMarkup{InlineKeyboard: rows},
	})
	if err != nil {
		return err
	}
	if msg == nil || msg.MessageID == 0 {
		return nil
	}
	p.message = msg.MessageID
	p.sentAtMs = time.Now().UnixMilli()
	s.previewMu.Lock()
	defer s.previewMu.Unlock()
	if s.previews == nil {
		s.previews = make(map[int64]previewSession)
	}
	for id, old := range s.previews {
		if !now.Before(old.expires) {
			delete(s.previews, id)
		}
	}
	s.previews[user] = p
	return nil
}

func (s *Service) previewAnswer(user int64, message int, nonce, value string) string {
	s.previewMu.Lock()
	defer s.previewMu.Unlock()
	p, ok := s.previews[user]
	if !ok || p.message != message || p.nonce != nonce || !time.Now().Before(p.expires) {
		return "预览已过期，请重新打开。"
	}
	if p.sentAtMs > 0 && time.Now().UnixMilli()-p.sentAtMs < 600 {
		delete(s.previews, user)
		return "触发防抢点（600ms 内），正式验证会直接计一次失败哦。重新预览再试试。"
	}
	if !strings.HasPrefix(value, "ok") {
		delete(s.previews, user)
		return "不对哦，正式验证会立刻换一张新动态图。"
	}
	delete(s.previews, user)
	return "✅ 预览通过，手感不错。群权限保持原状。"
}

// Keep unused import check clean when captcha package is referenced.
var _ = captcha.CodeLength
