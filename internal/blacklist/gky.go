package blacklist

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const defaultGKYMinInterval = 334 * time.Millisecond // <= 3 req/s

// GKYProvider is an optional HTML lookup provider with a built-in <= 3 req/s rate limiter.
// Disabled by default per group policy; always fails open (LevelUnknown) on error.
type GKYProvider struct {
	BaseURL     string
	Client      *http.Client
	Timeout     time.Duration
	MinInterval time.Duration
	Now         func() time.Time

	mu      sync.Mutex
	lastReq time.Time
}

func NewGKYProvider(baseURL string, client *http.Client) *GKYProvider {
	if client == nil {
		client = &http.Client{
			Timeout:       1500 * time.Millisecond,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	return &GKYProvider{
		BaseURL:     strings.TrimRight(baseURL, "/"),
		Client:      client,
		Timeout:     1500 * time.Millisecond,
		MinInterval: defaultGKYMinInterval,
		Now:         time.Now,
	}
}

func (g *GKYProvider) Name() string { return "gky" }

func (g *GKYProvider) allowRate() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	if g.Now != nil {
		now = g.Now()
	}
	minGap := g.MinInterval
	if minGap <= 0 {
		minGap = defaultGKYMinInterval
	}
	if !g.lastReq.IsZero() && now.Sub(g.lastReq) < minGap {
		return false
	}
	g.lastReq = now
	return true
}

func (g *GKYProvider) Check(ctx context.Context, userID int64) LookupResult {
	res := LookupResult{Source: g.Name(), Level: LevelUnknown}
	if g == nil || g.BaseURL == "" || g.Client == nil {
		return res
	}
	if !g.allowRate() {
		res.Err = errors.New("gky rate limited")
		return res
	}
	timeout := g.Timeout
	if timeout <= 0 {
		timeout = 1500 * time.Millisecond
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	target := g.BaseURL + "/" + strconv.FormatInt(userID, 10)
	req, err := http.NewRequestWithContext(callCtx, http.MethodGet, target, nil)
	if err != nil {
		res.Err = errors.New("gky request init failed")
		return res
	}
	resp, err := g.Client.Do(req)
	if err != nil {
		res.Err = errors.New("gky request failed")
		return res
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		res.Level = LevelClean
		return res
	}
	if resp.StatusCode != http.StatusOK {
		res.Err = errors.New("gky http status " + strconv.Itoa(resp.StatusCode))
		return res
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 128<<10))
	if err != nil {
		res.Err = errors.New("gky read failed")
		return res
	}
	lower := strings.ToLower(string(raw))
	if strings.Contains(lower, "spammer") || strings.Contains(lower, "scammer") ||
		strings.Contains(lower, "blacklisted") || strings.Contains(lower, "黑名单") || strings.Contains(lower, "骗子") {
		res.Level = LevelMedium
		res.Reason = "GKY 名单命中"
		return res
	}
	res.Level = LevelClean
	return res
}
