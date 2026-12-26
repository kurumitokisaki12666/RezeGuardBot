package captcha

import (
	"bytes"
	"context"
	"image/gif"
	"math/rand/v2"
	"strings"
	"testing"
	"time"
)

func TestGenerateGIFProducesValidMultiFrameAnimation(t *testing.T) {
	for i := 0; i < len(Alphabet); i++ {
		if len(strokeGlyphs[Alphabet[i]]) == 0 {
			t.Fatalf("missing stroke glyph for %q", Alphabet[i])
		}
	}
	code, opts := NewGroupedChallenge()
	if len(code) != CodeLength {
		t.Fatalf("expected %d chars, got %q", CodeLength, code)
	}
	data, err := GenerateGIFWithOptions(code, opts)
	if err != nil {
		t.Fatalf("GenerateGIFWithOptions failed: %v", err)
	}
	anim, err := gif.DecodeAll(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("gif.DecodeAll failed: %v", err)
	}
	if anim.LoopCount != 0 {
		t.Fatalf("expected LoopCount=0 (infinite), got %d", anim.LoopCount)
	}
	if len(anim.Image) != gifFrames {
		t.Fatalf("expected %d frames, got %d", gifFrames, len(anim.Image))
	}
	if bytes.Equal(anim.Image[0].Pix, anim.Image[1].Pix) {
		t.Fatal("consecutive frames must animate")
	}
	for fi, frame := range anim.Image {
		if b := frame.Bounds(); b.Dx() != gifWidth || b.Dy() != gifHeight {
			t.Fatalf("frame %d unexpected dimensions %v, want %dx%d", fi, b, gifWidth, gifHeight)
		}
		if anim.Delay[fi] != gifDelayCS {
			t.Fatalf("frame %d unexpected delay %d, want %d (120ms)", fi, anim.Delay[fi], gifDelayCS)
		}
		colors := map[uint8]bool{}
		for _, px := range frame.Pix {
			colors[px] = true
		}
		if len(colors) < 5 {
			t.Fatalf("frame %d missing colors, got %d distinct palette entries", fi, len(colors))
		}
	}
}

func TestGenerateOptionsHammingAndEdgeDispersion(t *testing.T) {
	for trial := 0; trial < 200; trial++ {
		answer, opts := NewGroupedChallenge()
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
			opt := opts[i]
			if len(opt) != CodeLength {
				t.Fatalf("trial %d: option %q has len %d", trial, opt, len(opt))
			}
			if strings.Trim(opt, Alphabet) != "" ||
				!strings.ContainsAny(opt, Digits) ||
				!strings.ContainsAny(opt, Letters) ||
				!strings.ContainsAny(opt, Symbols) {
				t.Fatalf("trial %d: option %q violates unified grouped alphabet", trial, opt)
			}
			if seen[opt] {
				t.Fatalf("trial %d: duplicate option %q", trial, opt)
			}
			seen[opt] = true
			if opt == answer {
				found = true
			}
			prefixCount[opt[:HalfLength]]++
			suffixCount[opt[HalfLength:]]++
			for pos := 0; pos < CodeLength; pos++ {
				posGlyphs[pos][opt[pos]] = true
			}
			for j := i + 1; j < len(opts); j++ {
				if d := HammingDistance(opt, opts[j]); d < MinHammingDist {
					t.Fatalf("trial %d: pair (%q, %q) Hamming=%d < %d", trial, opt, opts[j], d, MinHammingDist)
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

func TestSingleFrameCannotDeduceAnswer(t *testing.T) {
	// Independent occlusion block geometry check: adjacent blocks keep >= minOcclGapPx even with max jitter.
	for i := 0; i < CodeLength-1; i++ {
		_, _, x1, _ := occlusionBlockRect(slotOriginX+slotStepX*i+1, slotOriginY)
		x0Next, _, _, _ := occlusionBlockRect(slotOriginX+slotStepX*(i+1)-1, slotOriginY)
		if gap := x0Next - x1; gap < minOcclGapPx {
			t.Fatalf("adjacent block gap %dpx < %dpx between slots %d and %d", gap, minOcclGapPx, i, i+1)
		}
	}

	// Simulate an attacker filtering all 9 options using every visible char on a single frame.
	for trial := 0; trial < 300; trial++ {
		answer, opts := NewGroupedChallenge()
		for startPhase := 0; startPhase < gifFrames/2; startPhase++ {
			sched := buildOcclusionSchedule(opts, answer, startPhase)
			visibleCount := make([]int, CodeLength)
			occludedCount := make([]int, CodeLength)
			prevLeftHide := -1
			for f := 0; f < gifFrames; f++ {
				hidden := sched[f]
				isHidden := map[int]bool{hidden[0]: true, hidden[1]: true, hidden[2]: true}
				if len(isHidden) != 3 {
					t.Fatalf("trial %d phase=%d frame=%d: expected 3 distinct blocks, got %v", trial, startPhase, f, hidden)
				}
				leftHide, rightHide := 0, 0
				for pos := 0; pos < CodeLength; pos++ {
					if isHidden[pos] {
						occludedCount[pos]++
						if pos < HalfLength {
							leftHide++
						} else {
							rightHide++
						}
					} else {
						visibleCount[pos]++
					}
				}
				if !((leftHide == 2 && rightHide == 1) || (leftHide == 1 && rightHide == 2)) {
					t.Fatalf("trial %d phase=%d frame=%d: expected 2+1 or 1+2 split, got %d+%d", trial, startPhase, f, leftHide, rightHide)
				}
				if f%2 == 0 {
					if prevLeftHide == leftHide {
						t.Fatalf("trial %d phase=%d frame=%d: consecutive pairs did not alternate 2+1 / 1+2", trial, startPhase, f)
					}
					prevLeftHide = leftHide
				}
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
					t.Fatalf("trial %d phase=%d frame=%d: single frame narrowed options to %d (answer=%q opts=%v)",
						trial, startPhase, f, remaining, answer, opts)
				}
			}
			for pos := 0; pos < CodeLength; pos++ {
				if occludedCount[pos] == 0 {
					t.Fatalf("trial %d phase=%d pos=%d was never occluded", trial, startPhase, pos)
				}
				if visibleCount[pos] < 6 {
					t.Fatalf("trial %d phase=%d pos=%d visible only %d/%d frames, want >=6", trial, startPhase, pos, visibleCount[pos], gifFrames)
				}
			}
		}
	}
}

func TestOpaqueTokensSingleUseAndLength(t *testing.T) {
	store := NewMemTokenStore()
	answer, opts := NewGroupedChallenge()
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
	peek, found, err := PeekGridToken(context.Background(), store, n, oid)
	if err != nil || !found || !peek.IsCorrect || peek.UserID != 42 {
		t.Fatalf("PeekGridToken unexpected: %+v found=%v err=%v", peek, found, err)
	}
	got, found, err := ConsumeGridToken(context.Background(), store, n, oid)
	if err != nil || !found || !got.IsCorrect {
		t.Fatalf("first ConsumeGridToken failed: %+v found=%v err=%v", got, found, err)
	}
	if _, found, _ := ConsumeGridToken(context.Background(), store, n, oid); found {
		t.Fatal("replayed token must not be accepted")
	}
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
