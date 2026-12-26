package bot

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/kurumiZafkiel12/RezeGuardBot/internal/imgscan"
	"github.com/kurumiZafkiel12/RezeGuardBot/internal/storage"
	"github.com/mymmrac/telego"
)

func (s *Service) imgScanCache() imgscan.Cache {
	if c, ok := s.Sessions.(imgscan.Cache); ok {
		return c
	}
	return nil
}

func (s *Service) imgScanWorkers() *imgscan.WorkerPool {
	s.imgOnce.Do(func() {
		if s.ImgWorkers == nil {
			s.ImgWorkers = imgscan.NewWorkerPool(3)
		}
	})
	return s.ImgWorkers
}

func extractImageFile(msg *telego.Message) (fileID, uniqueID string, ok bool) {
	if msg == nil {
		return "", "", false
	}
	if len(msg.Photo) > 0 {
		best := msg.Photo[len(msg.Photo)-1]
		return best.FileID, best.FileUniqueID, true
	}
	if msg.Document != nil && strings.HasPrefix(strings.ToLower(msg.Document.MimeType), "image/") {
		return msg.Document.FileID, msg.Document.FileUniqueID, true
	}
	return "", "", false
}

func (s *Service) downloadTelegramImage(ctx context.Context, fileID string) (image.Image, error) {
	file, err := s.API.GetFile(ctx, &telego.GetFileParams{FileID: fileID})
	if err != nil || file == nil || file.FilePath == "" {
		return nil, fmt.Errorf("getFile failed")
	}
	url := s.API.FileDownloadURL(file.FilePath)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("file download status %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 5<<20))
	if err != nil {
		return nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	return img, err
}

// evaluateImageText feeds QR-decoded payloads or VLM OCR text directly back into
// the existing Chinese anti-obfuscation engine and link policy.
func (s *Service) evaluateImageText(ctx context.Context, msg *telego.Message, text string) (bool, string) {
	if strings.TrimSpace(text) == "" {
		return false, ""
	}
	if ok, reason := detectTextAd(text); ok {
		return true, reason
	}
	fakeMsg := &telego.Message{Chat: msg.Chat, Text: text}
	links := messageLinks(fakeMsg, text)
	if len(links) > 0 {
		cp, _ := s.Store.ContentPolicy(ctx, msg.Chat.ID)
		if blocked, err := s.blockedLinks(ctx, fakeMsg, links, cp.Domains); err == nil && blocked {
			return true, "图片内含风险/引流链接"
		}
		for _, l := range links {
			if isRiskyOrInviteURL(l) {
				return true, "图片内含高危拉人/短链"
			}
		}
	}
	return false, ""
}

// ScanImageContent runs zero-cost local checks (cache, QR, pHash) for ALL non-admin,
// non-whitelisted members (catching sleeper accounts), and gates optional VLM OCR
// to low-trust/new members or images with risky captions.
func (s *Service) scanImageMessage(ctx context.Context, msg *telego.Message, body string, edited bool) {
	fileID, uniqueID, ok := extractImageFile(msg)
	if !ok {
		return
	}
	group, user := msg.Chat.ID, msg.From.ID
	if dry, _ := s.Store.DryRun(ctx, group); dry {
		return
	}
	if trusted, _ := s.Store.Trusted(ctx, group, user); trusted {
		return
	}
	cfg, err := s.Store.ImgScanConfig(ctx, group)
	if err != nil || !cfg.Enabled || (!cfg.QREnabled && !cfg.PHashEnabled && !cfg.VLMEnabled) {
		return
	}
	member, err := s.member(ctx, group, user)
	if err != nil || member.MemberStatus() != telego.MemberStatusMember {
		return
	}
	_ = edited

	// 1. Check rule-versioned Redis cache first (zero cost).
	cache := s.imgScanCache()
	if uniqueID != "" {
		if cv, hit := imgscan.LookupCache(ctx, cache, uniqueID); hit {
			if cv.Matched {
				allowBan := cv.Engine != "phash"
				if !allowBan {
					joinedAt, _ := s.Store.MemberJoinedAt(ctx, group, user)
					allowBan = !(joinedAt > 0 && time.Now().Unix()-joinedAt >= 7*86400)
				}
				s.handleImageMatch(ctx, msg, uniqueID, cv.Engine, cv.Reason, cv.PHash, allowBan)
			}
			return
		}
	}

	// Capture whether user qualifies for optional VLM OCR gate.
	allowVLM := cfg.VLMEnabled && s.ImgVLM != nil && s.ImgVLM.Configured()
	if allowVLM && cfg.NewbieOnly {
		joinedAt, _ := s.Store.MemberJoinedAt(ctx, group, user)
		isNew := joinedAt == 0 || time.Now().Unix()-joinedAt < 7*86400
		hasLinkCap := len(messageLinks(msg, body)) > 0 || hasLinkAdIntent(body)
		allowVLM = isNew || hasLinkCap
	}

	// Run decoding/hashing/VLM asynchronously on bounded 2-4 worker pool.
	s.imgScanWorkers().Submit(context.WithoutCancel(ctx), func(wCtx context.Context) {
		callCtx, cancel := context.WithTimeout(wCtx, 15*time.Second)
		defer cancel()
		img, dErr := s.downloadTelegramImage(callCtx, fileID)
		if dErr != nil || img == nil {
			return
		}
		var hash uint64
		if cfg.PHashEnabled {
			if h, hErr := imgscan.ComputePHash(img); hErr == nil {
				hash = h
				if known, kErr := s.Store.SpamImageHashes(callCtx, group, imgscan.PHashAlgoVer); kErr == nil && len(known) > 0 {
					entries := make([]imgscan.PHashEntry, 0, len(known))
					for _, k := range known {
						entries = append(entries, imgscan.PHashEntry{ID: k.ID, GroupID: k.GroupID, AlgoVer: k.AlgoVer, Hash: k.PHashU64})
					}
					level, _, dist := imgscan.MatchPHash(hash, entries)
					if level == imgscan.PHashHit {
						reason := fmt.Sprintf("又是同款广告图（pHash 指纹距离=%d），已经拆掉", dist)
						imgscan.SaveCache(callCtx, cache, uniqueID, imgscan.CachedVerdict{Matched: true, Engine: "phash", Reason: reason, PHash: hash})
						joinedAt, _ := s.Store.MemberJoinedAt(callCtx, group, user)
						isEstablished := joinedAt > 0 && time.Now().Unix()-joinedAt >= 7*86400
						// For established members, pHash alone deletes+logs without auto-banning.
						s.handleImageMatch(callCtx, msg, uniqueID, "phash", reason, hash, !isEstablished)
						return
					}
					if level == imgscan.PHashSuspect {
						_ = s.Store.AuditAction(callCtx, group, user, "GO_IMG_PHASH_SUSPECT", fmt.Sprintf("dist=%d", dist))
					}
				}
			}
		}
		if cfg.QREnabled {
			for _, qrText := range imgscan.DecodeQRCodes(img) {
				if matched, reason := s.evaluateImageText(callCtx, msg, qrText); matched {
					fullReason := "这张图里藏了引线（二维码引流：" + reason + "），已经拆掉"
					imgscan.SaveCache(callCtx, cache, uniqueID, imgscan.CachedVerdict{Matched: true, Engine: "qr", Reason: fullReason, PHash: hash})
					s.handleImageMatch(callCtx, msg, uniqueID, "qr", fullReason, hash, true)
					return
				}
			}
		}
		if allowVLM {
			ocrText, vErr := s.ImgVLM.ExtractText(callCtx, group, cfg.DailyVLMQuota, img)
			if vErr == nil && ocrText != "" {
				if matched, reason := s.evaluateImageText(callCtx, msg, ocrText); matched {
					fullReason := "这张图里的字藏了引线（OCR：" + reason + "），已经拆掉"
					imgscan.SaveCache(callCtx, cache, uniqueID, imgscan.CachedVerdict{Matched: true, Engine: "vlm", Reason: fullReason, PHash: hash})
					s.handleImageMatch(callCtx, msg, uniqueID, "vlm", fullReason, hash, true)
					return
				}
			}
		}
		imgscan.SaveCache(callCtx, cache, uniqueID, imgscan.CachedVerdict{Matched: false, Engine: "clean", PHash: hash})
	})
}

var imgUndoMu sync.Mutex
var imgUndoUniqueID = map[int64]string{}

func (s *Service) handleImageMatch(ctx context.Context, msg *telego.Message, uniqueID, engine, reason string, hash uint64, allowBan bool) {
	s.recordStat(ctx, msg.Chat.ID, "block_img")
	_ = s.API.DeleteMessage(ctx, &telego.DeleteMessageParams{ChatID: chat(msg.Chat.ID), MessageID: msg.MessageID})
	if !allowBan {
		_ = s.Store.AuditAction(ctx, msg.Chat.ID, msg.From.ID, "GO_IMG_DELETE_"+strings.ToUpper(engine), reason)
		return
	}
	sc := storage.Case{
		Group: msg.Chat.ID, User: msg.From.ID, Created: time.Now().Unix(), Until: 0,
		Source: fmt.Sprintf("img:%d:%s", msg.MessageID, engine), Kind: "ban", Name: msg.From.FirstName, Reason: reason,
	}
	if err := s.applySanction(ctx, sc); err == nil {
		if cid, lErr := s.Store.LatestCase(ctx, msg.Chat.ID, msg.From.ID); lErr == nil && cid > 0 {
			if hash != 0 {
				_ = s.Store.AddSpamImageHash(ctx, storage.SpamImageHash{
					GroupID: msg.Chat.ID, AlgoVer: imgscan.PHashAlgoVer, PHashU64: hash, SourceSanctionID: cid,
				})
			}
			if uniqueID != "" {
				if cache := s.imgScanCache(); cache != nil {
					imgscan.SaveCaseUniqueID(ctx, cache, cid, uniqueID)
				} else {
					imgUndoMu.Lock()
					if len(imgUndoUniqueID) >= 1024 {
						clear(imgUndoUniqueID)
					}
					imgUndoUniqueID[cid] = uniqueID
					imgUndoMu.Unlock()
				}
			}
		}
	}
}

func (s *Service) undoImageSanctionArtifacts(ctx context.Context, caseID int64) {
	_ = s.Store.DeleteSpamImageHashBySanction(ctx, caseID)
	cache := s.imgScanCache()
	uid := imgscan.PopCaseUniqueID(ctx, cache, caseID)
	imgUndoMu.Lock()
	if memUID := imgUndoUniqueID[caseID]; memUID != "" {
		if uid == "" {
			uid = memUID
		}
		delete(imgUndoUniqueID, caseID)
	}
	imgUndoMu.Unlock()
	if uid != "" {
		imgscan.InvalidateCache(ctx, cache, uid)
	}
}
