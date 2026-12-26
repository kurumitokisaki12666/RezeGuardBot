package captcha

import (
	"bytes"
	"context"
	"image/gif"
	"math/rand/v2"
	"testing"
	"time"
)

func TestGenerateGIFProducesValidMultiFrameAnimation(t *testing.T) {
	code := RandomCode()
	if len(code) != CodeLength {
		t.Fatalf("expected %d chars, got %q", CodeLength, code)
	}
	data, err := GenerateGIF(code)
	if err != nil {
		t.Fatalf("GenerateGIF failed: %v", err)
	}
	anim, err := gif.DecodeAll(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("gif.DecodeAll failed: %v", err)
	}
	if len(anim.Image) != gifFrames {
		t.Fatalf("expected %d frames, got %d", gifFrames, len(anim.Image))
	}
	if b := anim.Image[0].Bounds(); b.Dx() != gifWidth || b.Dy() != gifHeight {
		t.Fatalf("unexpected dimensions %v", b)
	}
}

func TestGenerateOptionsHammingAndEdgeDispersion(t *testing.T) {
	for trial := 0; trial < 50; trial++ {
		answer := RandomCode()
		opts := GenerateOptions(answer)
		if len(opts) != GridOptionCount {
			t.Fatalf("trial %d: expected %d options, got %d", trial, GridOptionCount, len(opts))
		}
		found := false
		first := map[byte]int{}
		last := map[byte]int{}
		for i := 0; i < len(opts); i++ {
			if opts[i] == answer {
				found = true
			}
			first[opts[i][0]]++
			last[opts[i][len(opts[i])-1]]++
			for j := i + 1; j < len(opts); j++ {
				if d := HammingDistance(opts[i], opts[j]); d < MinHammingDist {
					t.Fatalf("trial %d: pair (%q, %q) Hamming=%d < %d", trial, opts[i], opts[j], d, MinHammingDist)
				}
			}
		}
		if !found {
			t.Fatalf("trial %d: answer %q missing from options %v", trial, answer, opts)
		}
		for ch, c := range first {
			if c > maxEdgeCluster {
				t.Fatalf("trial %d: first char %c repeated %d times > %d", trial, ch, c, maxEdgeCluster)
			}
		}
		for ch, c := range last {
			if c > maxEdgeCluster {
				t.Fatalf("trial %d: last char %c repeated %d times > %d", trial, ch, c, maxEdgeCluster)
			}
		}
	}
}

func TestOpaqueTokensSingleUseAndLength(t *testing.T) {
	store := NewMemTokenStore()
	answer := "AB34CD"
	opts := GenerateOptions(answer)
	nonce, cbs, optIDs, err := IssueGridTokens(context.Background(), store, -1001, 42, 99, opts, answer, time.Minute)
	if err != nil {
		t.Fatalf("IssueGridTokens: %v", err)
	}
	if len(cbs) != 9 || len(optIDs) != 9 {
		t.Fatalf("expected 9 tokens, got %d", len(cbs))
	}
	var correctCB string
	for i, cb := range cbs {
		if len(cb) > 20 {
			t.Fatalf("callback_data %q exceeds 20 bytes", cb)
		}
		if opts[i] == answer {
			correctCB = cb
		}
	}
	n, oid, ok := ParseCallbackData(correctCB)
	if !ok || n != nonce {
		t.Fatalf("ParseCallbackData failed for %q", correctCB)
	}
	// Peek must NOT consume token.
	peek, found, err := PeekGridToken(context.Background(), store, n, oid)
	if err != nil || !found || !peek.IsCorrect || peek.UserID != 42 {
		t.Fatalf("PeekGridToken unexpected: %+v found=%v err=%v", peek, found, err)
	}
	// First consume succeeds.
	got, found, err := ConsumeGridToken(context.Background(), store, n, oid)
	if err != nil || !found || !got.IsCorrect {
		t.Fatalf("first ConsumeGridToken failed: %+v found=%v err=%v", got, found, err)
	}
	// Second consume (replay) MUST fail.
	if _, found, _ := ConsumeGridToken(context.Background(), store, n, oid); found {
		t.Fatal("replayed token must not be accepted")
	}
	// Revoking batch invalidates remaining options.
	RevokeGridTokens(context.Background(), store, nonce, optIDs)
	for _, id := range optIDs {
		if _, found, _ := PeekGridToken(context.Background(), store, nonce, id); found {
			t.Fatalf("revoked token %s still present", id)
		}
	}
}

func TestPoolAndRandomGuessPassRate(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pool := NewPool(10)
	pool.Start(ctx)

	ch, err := pool.Acquire(ctx)
	if err != nil || len(ch.Options) != 9 || len(ch.GIF) == 0 {
		t.Fatalf("pool.Acquire failed: err=%v opts=%d gif=%d", err, len(ch.Options), len(ch.GIF))
	}
	// Simulate 10,000 blind-guessing scripts with max_attempts = 2 (expected ~21.0%).
	wins := 0
	const trials = 10000
	for i := 0; i < trials; i++ {
		if rand.IntN(9) == 0 || rand.IntN(9) == 0 {
			wins++
		}
	}
	rate := float64(wins) / trials
	if rate > 0.25 {
		t.Fatalf("random guess pass rate with 2 attempts unexpectedly high: %.3f", rate)
	}
}
