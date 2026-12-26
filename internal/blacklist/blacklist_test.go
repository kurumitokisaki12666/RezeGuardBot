package blacklist

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type memCache struct {
	mu   sync.Mutex
	data map[string]string
}

func newMemCache() *memCache { return &memCache{data: map[string]string{}} }
func (m *memCache) Get(_ context.Context, k string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.data[k]
	return v, ok, nil
}
func (m *memCache) Set(_ context.Context, k, v string, _ time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[k] = v
	return nil
}
func (m *memCache) Del(_ context.Context, keys ...string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, k := range keys {
		delete(m.data, k)
	}
	return nil
}

type stubProvider struct {
	name string
	res  LookupResult
	wait time.Duration
}

func (s stubProvider) Name() string { return s.name }
func (s stubProvider) Check(ctx context.Context, _ int64) LookupResult {
	if s.wait > 0 {
		select {
		case <-time.After(s.wait):
		case <-ctx.Done():
			return LookupResult{Source: s.name, Level: LevelUnknown, Err: ctx.Err()}
		}
	}
	return s.res
}

func TestCASAuthFailOpenAndCircuitBreaker(t *testing.T) {
	var sawBearer atomic.Bool
	var status atomic.Int32
	status.Store(http.StatusUnauthorized)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer test-secret-key" {
			sawBearer.Store(true)
		}
		code := int(status.Load())
		w.WriteHeader(code)
		if code == http.StatusOK {
			_, _ = w.Write([]byte(`{"ok":true,"result":{"offenses":3}}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":false,"description":"error"}`))
	}))
	defer srv.Close()

	now := time.Now()
	p := NewCASProvider("test-secret-key", srv.URL, srv.Client())
	p.Now = func() time.Time { return now }
	p.MaxFails = 5
	p.Cooldown = 60 * time.Second

	// 401 -> LevelUnknown (fail-open), trip circuit after 5 failures
	for i := 0; i < 5; i++ {
		res := p.Check(context.Background(), 12345)
		if res.Level != LevelUnknown || res.Err == nil {
			t.Fatalf("attempt %d: expected LevelUnknown with err, got %+v", i+1, res)
		}
	}
	if !sawBearer.Load() {
		t.Fatal("expected CAS request to use Authorization: Bearer header")
	}
	if !p.CircuitOpen() {
		t.Fatal("expected CAS circuit breaker to open after 5 consecutive failures")
	}

	// While open, even if server recovers, returns circuit open immediately.
	status.Store(http.StatusOK)
	res := p.Check(context.Background(), 12345)
	if res.Level != LevelUnknown || res.Err == nil {
		t.Fatalf("expected fail-open while circuit open, got %+v", res)
	}

	// After 60s cooldown, half-open probe succeeds and closes circuit.
	now = now.Add(61 * time.Second)
	res = p.Check(context.Background(), 12345)
	if res.Level != LevelHigh {
		t.Fatalf("expected LevelHigh after recovery, got %+v", res)
	}
	if p.CircuitOpen() {
		t.Fatal("expected circuit breaker to close after successful probe")
	}
}

func TestCASStatus500AndTimeoutFailOpen(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("user_id") == "99" {
			time.Sleep(200 * time.Millisecond)
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	p := NewCASProvider("k", srv.URL, srv.Client())
	p.Timeout = 50 * time.Millisecond
	if res := p.Check(context.Background(), 1); res.Level != LevelUnknown {
		t.Fatalf("expected LevelUnknown on 500, got %+v", res)
	}
	if res := p.Check(context.Background(), 99); res.Level != LevelUnknown {
		t.Fatalf("expected LevelUnknown on timeout, got %+v", res)
	}
}

func TestLOLSFullDeltaMergePersistAndKeepOldOnFailure(t *testing.T) {
	var failFull atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/banlist.json":
			if failFull.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write([]byte(`[300, 100, 200, 100]`))
		case "/banlist-1h.json":
			_, _ = w.Write([]byte(`[200, 400, 50]`))
		case "/scammers.json":
			_, _ = w.Write([]byte(`[{"user_id":999,"names":["bad"]},{"user_id":888,"names":["worse"]}]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	p := NewLOLSProvider(dir, srv.Client(), nil)
	p.FullURL = srv.URL + "/banlist.json"
	p.FullTxtURL = ""
	p.DeltaURL = srv.URL + "/banlist-1h.json"
	p.DeltaTxtURL = ""
	p.ScammersURL = srv.URL + "/scammers.json"
	p.ScammersTxtURL = ""

	if err := p.RefreshFull(context.Background()); err != nil {
		t.Fatalf("RefreshFull: %v", err)
	}
	if err := p.RefreshDelta(context.Background()); err != nil {
		t.Fatalf("RefreshDelta: %v", err)
	}
	if err := p.RefreshScammers(context.Background()); err != nil {
		t.Fatalf("RefreshScammers: %v", err)
	}

	banCount, scamCount, _ := p.Stats()
	if banCount != 5 || scamCount != 2 {
		t.Fatalf("expected 5 deduplicated banlist IDs and 2 scammers, got ban=%d scam=%d", banCount, scamCount)
	}
	if res := p.Check(context.Background(), 999); res.Level != LevelHigh {
		t.Fatalf("scammer should be LevelHigh, got %+v", res)
	}
	if res := p.Check(context.Background(), 50); res.Level != LevelMedium {
		t.Fatalf("delta banlist ID should be LevelMedium, got %+v", res)
	}
	if res := p.Check(context.Background(), 123456); res.Level != LevelClean {
		t.Fatalf("unlisted ID should be LevelClean, got %+v", res)
	}

	// Failure must retain previous snapshot.
	failFull.Store(true)
	if err := p.RefreshFull(context.Background()); err == nil {
		t.Fatal("expected error when full endpoint returns 503")
	}
	banCountAfter, _, _ := p.Stats()
	if banCountAfter != 5 {
		t.Fatalf("expected snapshot to be preserved after failed refresh, got %d", banCountAfter)
	}

	// Disk persistence reload.
	if _, err := os.Stat(filepath.Join(dir, "banlist.bin")); err != nil {
		t.Fatalf("expected banlist.bin persisted: %v", err)
	}
	p2 := NewLOLSProvider(dir, srv.Client(), nil)
	if err := p2.LoadFromDisk(); err != nil {
		t.Fatalf("LoadFromDisk: %v", err)
	}
	if res := p2.Check(context.Background(), 400); res.Level != LevelMedium {
		t.Fatalf("expected reloaded snapshot to contain 400, got %+v", res)
	}
	if !p2.CheckScammer(888) {
		t.Fatal("expected reloaded scammers snapshot to contain 888")
	}
}

func TestFusionWhitelistTiersTimeoutAndCacheInvalidation(t *testing.T) {
	cache := newMemCache()
	f := &Fusion{
		CAS:          stubProvider{name: "cas", res: LookupResult{Source: "cas", Level: LevelHigh, Reason: "cas"}},
		LOLS:         stubProvider{name: "lols", res: LookupResult{Source: "lols", Level: LevelMedium, Reason: "lols"}},
		GKY:          stubProvider{name: "gky", res: LookupResult{Source: "gky", Level: LevelMedium, Reason: "gky"}},
		Cache:        cache,
		TotalTimeout: 200 * time.Millisecond,
	}

	// Whitelist overrides everything including local globalban & CAS.
	wl := f.Evaluate(context.Background(), -1001, 7, true, true, Policy{CASEnabled: true, LOLSEnabled: true, GKYEnabled: true})
	if wl.Decision != DecisionAllow || !wl.Whitelisted {
		t.Fatalf("whitelist must override all blacklists, got %+v", wl)
	}

	// Single medium source -> strict_captcha or log_only.
	med := f.Evaluate(context.Background(), -1001, 8, false, false, Policy{LOLSEnabled: true, MediumAction: "strict_captcha"})
	if med.Decision != DecisionStrictCaptcha || med.Confidence != "medium" {
		t.Fatalf("single LOLS banlist hit should be strict_captcha, got %+v", med)
	}
	logOnly := f.Evaluate(context.Background(), -1001, 8, false, false, Policy{LOLSEnabled: true, MediumAction: "log_only"})
	if logOnly.Decision != DecisionLogOnly {
		t.Fatalf("log_only policy should return DecisionLogOnly, got %+v", logOnly)
	}

	// >= 2 medium external sources -> high confidence block.
	two := f.Evaluate(context.Background(), -1001, 9, false, false, Policy{LOLSEnabled: true, GKYEnabled: true})
	if two.Decision != DecisionBlock || two.Confidence != "high" {
		t.Fatalf("2 external sources should escalate to block, got %+v", two)
	}

	// CAS hit cached, then invalidated.
	hi := f.Evaluate(context.Background(), -1001, 10, false, false, Policy{CASEnabled: true})
	if hi.Decision != DecisionBlock {
		t.Fatalf("CAS hit should block, got %+v", hi)
	}
	if _, ok, _ := cache.Get(context.Background(), cacheKey("cas", 10)); !ok {
		t.Fatal("expected CAS positive verdict to be cached")
	}
	if err := f.InvalidateUser(context.Background(), 10); err != nil {
		t.Fatalf("InvalidateUser: %v", err)
	}
	if _, ok, _ := cache.Get(context.Background(), cacheKey("cas", 10)); ok {
		t.Fatal("expected CAS positive cache to be cleared after invalidation")
	}

	// Slow source times out cleanly and fails open.
	slowFusion := &Fusion{
		CAS:          stubProvider{name: "cas", res: LookupResult{Source: "cas", Level: LevelHigh}, wait: 300 * time.Millisecond},
		TotalTimeout: 40 * time.Millisecond,
	}
	timeoutResp := slowFusion.Evaluate(context.Background(), -1001, 11, false, false, Policy{CASEnabled: true})
	if timeoutResp.Decision != DecisionAllow {
		t.Fatalf("timeout must fail open, got %+v", timeoutResp)
	}
}

func TestLOLSEmptyBanlistAndLinearMerge(t *testing.T) {
	p := NewLOLSProvider("", nil, nil)
	p.ReplaceSnapshots(nil, []int64{999})
	if res := p.Check(context.Background(), 999); res.Level != LevelHigh {
		t.Fatalf("scammer must still hit High even when banlist empty, got %+v", res)
	}
	if res := p.Check(context.Background(), 123); res.Level != LevelUnknown {
		t.Fatalf("non-scammer must return LevelUnknown when banlist not loaded, got %+v", res)
	}

	base := []int64{10, 20, 30, 40}
	same := MergeSortedIDs(base, []int64{20, 40})
	if &same[0] != &base[0] {
		t.Fatal("expected zero-alloc return when delta adds no new IDs")
	}
	merged := MergeSortedIDs(base, []int64{35, 5, 20, 50, -1, 0, 35})
	want := []int64{5, 10, 20, 30, 35, 40, 50}
	if len(merged) != len(want) {
		t.Fatalf("merged=%v want=%v", merged, want)
	}
	for i := range want {
		if merged[i] != want[i] {
			t.Fatalf("merged[%d]=%d want=%d (%v)", i, merged[i], want[i], merged)
		}
	}
}
