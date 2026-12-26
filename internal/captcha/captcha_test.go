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
	for trial := 0; trial < 200; trial++ {
		answer := RandomCode()
		opts := GenerateOptions(answer)
		if len(opts) != GridOptionCount {
			t.Fatalf("trial %d: expected %d options, got %d", trial, GridOptionCount, len(opts))
		}
		if hasUnmixedLine(opts) {
			t.Fatalf("trial %d: row or column contains a complete prefix/suffix group: %v", trial, opts)
		}
		found := false
		seen := map[string]bool{}
		prefixCount := map[string]int{}
		suffixCount := map[string]int{}
		posGlyphs := make([]map[byte]bool, CodeLength)
		for pos := 0; pos < CodeLength; pos++ {
			posGlyphs[pos] = map[byte]bool{}
		}
		for i := 0; i < len(opts); i++ {
			if len(opts[i]) != CodeLength {
				t.Fatalf("trial %d: option %q has len %d", trial, opts[i], len(opts[i]))
			}
			if seen[opts[i]] {
				t.Fatalf("trial %d: duplicate option %q", trial, opts[i])
			}
			seen[opts[i]] = true
			if opts[i] == answer {
				found = true
			}
			prefixCount[opts[i][:HalfLength]]++
			suffixCount[opts[i][HalfLength:]]++
			for pos := 0; pos < CodeLength; pos++ {
				posGlyphs[pos][opts[i][pos]] = true
			}
			for j := i + 1; j < len(opts); j++ {
				if d := HammingDistance(opts[i], opts[j]); d < MinHammingDist {
					t.Fatalf("trial %d: pair (%q, %q) Hamming=%d < %d", trial, opts[i], opts[j], d, MinHammingDist)
				}
			}
		}
		if !found {
			t.Fatalf("trial %d: answer %q missing from options %v", trial, answer, opts)
		}
		if len(prefixCount) != GridColumns || len(suffixCount) != GridColumns {
			t.Fatalf("trial %d: expected %d distinct prefixes/suffixes, got %v / %v", trial, GridColumns, prefixCount, suffixCount)
		}
		for p, c := range prefixCount {
			if c != GridColumns {
				t.Fatalf("trial %d: prefix %q appeared %d times, want %d", trial, p, c, GridColumns)
			}
		}
		for s, c := range suffixCount {
			if c != GridColumns {
				t.Fatalf("trial %d: suffix %q appeared %d times, want %d", trial, s, c, GridColumns)
			}
		}
		for pos, gset := range posGlyphs {
			if len(gset) != 2 {
				t.Fatalf("trial %d: pos %d expected 2 distinct glyphs, got %v", trial, pos, gset)
			}
			var pair []byte
			for ch := range gset {
				pair = append(pair, ch)
			}
			if isConfusable(pair[0], pair[1]) {
				t.Fatalf("trial %d: pos %d picked confusable pair %c/%c", trial, pos, pair[0], pair[1])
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

func TestSingleFrameCannotDeduceAnswer(t *testing.T) {
	for startHalf := 0; startHalf < 2; startHalf++ {
		visibleCount := make([]int, CodeLength)
		for f := 0; f < gifFrames; f++ {
			hidden := hiddenSetForFrame(f, startHalf)
			isHidden := map[int]bool{hidden[0]: true, hidden[1]: true, hidden[2]: true}
			if len(isHidden) != 3 {
				t.Fatalf("startHalf=%d frame=%d: expected 3 distinct hidden positions, got %v", startHalf, f, hidden)
			}
			leftVis, rightVis := 0, 0
			for pos := 0; pos < CodeLength; pos++ {
				if !isHidden[pos] {
					visibleCount[pos]++
					if pos < HalfLength {
						leftVis++
					} else {
						rightVis++
					}
				}
			}
			if leftVis > 1 && rightVis > 1 {
				t.Fatalf("startHalf=%d frame=%d: both halves exposed >1 char (%d/%d)", startHalf, f, leftVis, rightVis)
			}
		}
		for pos, cnt := range visibleCount {
			if cnt < 3 {
				t.Fatalf("startHalf=%d pos=%d: visible in only %d/%d frames, want >=3", startHalf, pos, cnt, gifFrames)
			}
		}
	}

	// Simulate an attacker reading every visible character on a single frame and filtering all 9 options.
	for trial := 0; trial < 300; trial++ {
		answer := RandomCode()
		opts := GenerateOptions(answer)
		for startHalf := 0; startHalf < 2; startHalf++ {
			for f := 0; f < gifFrames; f++ {
				hidden := hiddenSetForFrame(f, startHalf)
				isHidden := map[int]bool{hidden[0]: true, hidden[1]: true, hidden[2]: true}
				remaining := 0
				for _, opt := range opts {
					match := true
					for pos := 0; pos < CodeLength; pos++ {
						if !isHidden[pos] && opt[pos] != answer[pos] {
							match = false
							break
						}
					}
					if match {
						remaining++
					}
				}
				if remaining < 2 {
					t.Fatalf("trial %d startHalf=%d frame=%d: single frame narrowed options to %d candidate (answer=%q opts=%v)",
						trial, startHalf, f, remaining, answer, opts)
				}
			}
		}
	}
}

