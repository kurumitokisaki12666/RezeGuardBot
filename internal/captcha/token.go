package captcha

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

const tokenAlphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

// TokenPayload is stored server-side in Redis (or in-memory fallback) for opaque callback_data.
type TokenPayload struct {
	ChatID    int64 `json:"c"`
	UserID    int64 `json:"u"`
	VerifyID  int64 `json:"v"`
	IsCorrect bool  `json:"ok"`
}

// TokenStore stores and atomically consumes opaque verification button tokens.
type TokenStore interface {
	PutToken(ctx context.Context, key string, value string, ttl time.Duration) error
	PeekToken(ctx context.Context, key string) (string, bool, error)
	ConsumeToken(ctx context.Context, key string) (string, bool, error)
	DeleteTokens(ctx context.Context, keys ...string) error
}

// MemTokenStore is a concurrency-safe in-memory TokenStore for tests and fallback.
type MemTokenStore struct {
	mu    sync.Mutex
	items map[string]memTokenEntry
}

type memTokenEntry struct {
	val string
	exp time.Time
}

func NewMemTokenStore() *MemTokenStore {
	return &MemTokenStore{items: make(map[string]memTokenEntry)}
}

func (m *MemTokenStore) PutToken(_ context.Context, key, value string, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.items[key] = memTokenEntry{val: value, exp: time.Now().Add(ttl)}
	return nil
}

func (m *MemTokenStore) PeekToken(_ context.Context, key string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.items[key]
	if !ok {
		return "", false, nil
	}
	if !time.Now().Before(entry.exp) {
		delete(m.items, key)
		return "", false, nil
	}
	return entry.val, true, nil
}

func (m *MemTokenStore) ConsumeToken(_ context.Context, key string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.items[key]
	if !ok {
		return "", false, nil
	}
	delete(m.items, key)
	if !time.Now().Before(entry.exp) {
		return "", false, nil
	}
	return entry.val, true, nil
}

func (m *MemTokenStore) DeleteTokens(_ context.Context, keys ...string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, k := range keys {
		delete(m.items, k)
	}
	return nil
}

func randomTokenPart(n int) string {
	b := make([]byte, n)
	raw := make([]byte, n)
	_, _ = rand.Read(raw)
	for i := range b {
		b[i] = tokenAlphabet[int(raw[i])%len(tokenAlphabet)]
	}
	return string(b)
}

func tokenRedisKey(nonce, opt string) string {
	return fmt.Sprintf("reze:cap:tok:%s:%s", nonce, opt)
}

// IssueGridTokens registers 9 opaque callback_data tokens (`v:<nonce8>:<opt6>`, 17 bytes each)
// and returns the button callbacks aligned with options plus the nonce (for invalidation on rotate).
func IssueGridTokens(ctx context.Context, store TokenStore, chatID, userID, verifyID int64, options []string, answer string, ttl time.Duration) (nonce string, callbacks []string, optIDs []string, err error) {
	if store == nil {
		return "", nil, nil, errors.New("token store required")
	}
	nonce = randomTokenPart(8)
	callbacks = make([]string, len(options))
	optIDs = make([]string, len(options))
	seen := make(map[string]bool, len(options))
	for i, opt := range options {
		var oid string
		for {
			oid = randomTokenPart(6)
			if !seen[oid] {
				seen[oid] = true
				break
			}
		}
		payload := TokenPayload{
			ChatID:    chatID,
			UserID:    userID,
			VerifyID:  verifyID,
			IsCorrect: opt == answer,
		}
		raw, mErr := json.Marshal(payload)
		if mErr != nil {
			return "", nil, nil, mErr
		}
		if pErr := store.PutToken(ctx, tokenRedisKey(nonce, oid), string(raw), ttl); pErr != nil {
			return "", nil, nil, pErr
		}
		optIDs[i] = oid
		callbacks[i] = "v:" + nonce + ":" + oid // exactly 17 bytes
	}
	return nonce, callbacks, optIDs, nil
}

// ParseCallbackData extracts nonce8 and opt6 from `v:<nonce8>:<opt6>`.
func ParseCallbackData(data string) (nonce, opt string, ok bool) {
	rest, found := strings.CutPrefix(data, "v:")
	if !found {
		return "", "", false
	}
	nonce, opt, ok = strings.Cut(rest, ":")
	if !ok || len(nonce) != 8 || len(opt) != 6 {
		return "", "", false
	}
	return nonce, opt, true
}

// PeekGridToken reads a token payload without deleting it (used to verify responder identity before consuming).
func PeekGridToken(ctx context.Context, store TokenStore, nonce, opt string) (TokenPayload, bool, error) {
	var p TokenPayload
	if store == nil {
		return p, false, errors.New("token store required")
	}
	raw, found, err := store.PeekToken(ctx, tokenRedisKey(nonce, opt))
	if err != nil || !found {
		return p, false, err
	}
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return p, false, err
	}
	return p, true, nil
}

// ConsumeGridToken atomically consumes and deletes the token to prevent replay.
func ConsumeGridToken(ctx context.Context, store TokenStore, nonce, opt string) (TokenPayload, bool, error) {
	var p TokenPayload
	if store == nil {
		return p, false, errors.New("token store required")
	}
	raw, found, err := store.ConsumeToken(ctx, tokenRedisKey(nonce, opt))
	if err != nil || !found {
		return p, false, err
	}
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return p, false, err
	}
	return p, true, nil
}

// RevokeGridTokens invalidates a full batch of option tokens (e.g. when rotating on wrong/rush click).
func RevokeGridTokens(ctx context.Context, store TokenStore, nonce string, optIDs []string) {
	if store == nil || nonce == "" || len(optIDs) == 0 {
		return
	}
	keys := make([]string, len(optIDs))
	for i, oid := range optIDs {
		keys[i] = tokenRedisKey(nonce, oid)
	}
	_ = store.DeleteTokens(ctx, keys...)
}
