package blacklist

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"
)

const (
	defaultCASBaseURL      = "https://api.cas.chat/check"
	defaultCASFailures     = 5
	defaultCASCooldown     = 60 * time.Second
	defaultCASPerCallLimit = 1500 * time.Millisecond
)

// CASProvider checks Combot Anti-Spam System (CAS).
// Per https://cas.chat/api, every request requires an API key sent in
// `Authorization: Bearer <key>` header (or `api_key` query param). We always
// use the header so credentials never leak into URLs or HTTP access logs.
type CASProvider struct {
	URL      string
	Key      string
	Client   *http.Client
	Timeout  time.Duration
	Now      func() time.Time
	MaxFails int
	Cooldown time.Duration

	mu          sync.Mutex
	failures    int
	openUntil   time.Time
	halfOpenTry bool
}

func NewCASProvider(key, overrideURL string, client *http.Client) *CASProvider {
	endpoint := ""
	if key != "" {
		endpoint = defaultCASBaseURL
	}
	if overrideURL != "" {
		endpoint = overrideURL
	}
	if client == nil {
		client = &http.Client{
			Timeout:       defaultCASPerCallLimit,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	return &CASProvider{
		URL:      endpoint,
		Key:      key,
		Client:   client,
		Timeout:  defaultCASPerCallLimit,
		Now:      time.Now,
		MaxFails: defaultCASFailures,
		Cooldown: defaultCASCooldown,
	}
}

func (c *CASProvider) Name() string { return "cas" }

func (c *CASProvider) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *CASProvider) allow() (allowed, probe bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.openUntil.IsZero() {
		return true, false
	}
	if c.now().Before(c.openUntil) {
		return false, false
	}
	if c.halfOpenTry {
		return false, false
	}
	c.halfOpenTry = true
	return true, true
}

func (c *CASProvider) recordSuccess() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.failures = 0
	c.openUntil = time.Time{}
	c.halfOpenTry = false
}

func (c *CASProvider) recordFailure() {
	c.mu.Lock()
	defer c.mu.Unlock()
	maxFails := c.MaxFails
	if maxFails <= 0 {
		maxFails = defaultCASFailures
	}
	cooldown := c.Cooldown
	if cooldown <= 0 {
		cooldown = defaultCASCooldown
	}
	if c.halfOpenTry {
		c.halfOpenTry = false
		c.openUntil = c.now().Add(cooldown)
		c.failures = maxFails
		return
	}
	c.failures++
	if c.failures >= maxFails {
		c.openUntil = c.now().Add(cooldown)
	}
}

// CircuitOpen reports whether the CAS circuit breaker is currently open.
func (c *CASProvider) CircuitOpen() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return !c.openUntil.IsZero() && c.now().Before(c.openUntil)
}

func (c *CASProvider) Check(ctx context.Context, userID int64) LookupResult {
	res := LookupResult{Source: c.Name(), Level: LevelUnknown}
	if c == nil || c.URL == "" || c.Client == nil {
		return res
	}
	// Official CAS API requires an API key. Allow empty key only when URL is
	// overridden to a non-default local test endpoint.
	if c.Key == "" && c.URL == defaultCASBaseURL {
		return res
	}
	allowed, _ := c.allow()
	if !allowed {
		res.Err = errors.New("cas circuit open")
		return res
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = defaultCASPerCallLimit
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	u, err := url.Parse(c.URL)
	if err != nil {
		c.recordFailure()
		res.Err = errors.New("cas url invalid")
		return res
	}
	q := u.Query()
	q.Set("user_id", strconv.FormatInt(userID, 10))
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(callCtx, http.MethodGet, u.String(), nil)
	if err != nil {
		c.recordFailure()
		res.Err = errors.New("cas request init failed")
		return res
	}
	req.Header.Set("Accept", "application/json")
	if c.Key != "" {
		req.Header.Set("Authorization", "Bearer "+c.Key)
	}
	resp, err := c.Client.Do(req)
	if err != nil {
		c.recordFailure()
		res.Err = errors.New("cas request failed")
		return res
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden ||
		resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		c.recordFailure()
		res.Err = errors.New("cas http status " + strconv.Itoa(resp.StatusCode))
		return res
	}

	var body struct {
		OK        *bool                      `json:"ok"`
		Result    map[string]json.RawMessage `json:"result"`
		ErrorCode int                        `json:"error_code"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&body); err != nil {
		c.recordFailure()
		res.Err = errors.New("cas response parse failed")
		return res
	}
	if body.OK == nil {
		c.recordFailure()
		res.Err = errors.New("cas response missing ok")
		return res
	}
	if resp.StatusCode == http.StatusOK && *body.OK && body.Result != nil {
		c.recordSuccess()
		res.Level = LevelHigh
		res.Reason = "CAS 确诊反垃圾黑名单"
		return res
	}
	if !*body.OK && ((resp.StatusCode == http.StatusOK && (body.ErrorCode == 0 || body.ErrorCode == 404)) ||
		(resp.StatusCode == http.StatusNotFound && (body.ErrorCode == 0 || body.ErrorCode == 404))) {
		c.recordSuccess()
		res.Level = LevelClean
		return res
	}
	c.recordFailure()
	res.Err = errors.New("cas response unconfirmed")
	return res
}
