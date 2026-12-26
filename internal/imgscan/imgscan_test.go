package imgscan

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
	"github.com/nfnt/resize"
)

type memImgCache struct {
	mu sync.Mutex
	m  map[string]string
}

func newMemImgCache() *memImgCache { return &memImgCache{m: map[string]string{}} }
func (c *memImgCache) Get(_ context.Context, k string) (string, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.m[k]
	return v, ok, nil
}
func (c *memImgCache) Set(_ context.Context, k, v string, _ time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m[k] = v
	return nil
}
func (c *memImgCache) Del(_ context.Context, keys ...string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, k := range keys {
		delete(c.m, k)
	}
	return nil
}

func makeQRImage(t *testing.T, content string) image.Image {
	t.Helper()
	w := qrcode.NewQRCodeWriter()
	bm, err := w.Encode(content, gozxing.BarcodeFormat_QR_CODE, 220, 220, nil)
	if err != nil {
		t.Fatalf("encode QR: %v", err)
	}
	// Add clean white border (quiet zone) around the QR matrix.
	canvas := image.NewRGBA(image.Rect(0, 0, 280, 280))
	draw.Draw(canvas, canvas.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(canvas, image.Rect(30, 30, 250, 250), bm, image.Point{}, draw.Src)
	return canvas
}

func TestQRDecodeAndFiveRegionPoster(t *testing.T) {
	qrImg := makeQRImage(t, "https://t.me/+SpamInviteTest123")
	results := DecodeQRCodes(qrImg)
	if len(results) == 0 || results[0] != "https://t.me/+SpamInviteTest123" {
		t.Fatalf("expected QR payload decoded, got %v", results)
	}

	// Place QR in bottom-right corner of a larger poster.
	poster := image.NewRGBA(image.Rect(0, 0, 640, 640))
	draw.Draw(poster, poster.Bounds(), image.NewUniform(color.RGBA{R: 230, G: 235, B: 245, A: 255}), image.Point{}, draw.Src)
	draw.Draw(poster, image.Rect(360, 360, 640, 640), qrImg, image.Point{}, draw.Src)
	posterRes := DecodeQRCodes(poster)
	if len(posterRes) == 0 {
		t.Fatal("expected 5-region crop rescan to catch corner QR code")
	}
}

func TestPHashResizedVariantMatches(t *testing.T) {
	base := image.NewRGBA(image.Rect(0, 0, 320, 240))
	for y := 0; y < 240; y++ {
		for x := 0; x < 320; x++ {
			base.Set(x, y, color.RGBA{R: uint8((x * 2) % 255), G: uint8((y * 3) % 255), B: uint8(((x + y) / 2) % 255), A: 255})
		}
	}
	resized := resize.Resize(160, 120, base, resize.Bilinear)

	h1, err := ComputePHash(base)
	if err != nil {
		t.Fatal(err)
	}
	h2, err := ComputePHash(resized)
	if err != nil {
		t.Fatal(err)
	}
	lvl, _, dist := MatchPHash(h2, []PHashEntry{{ID: 1, AlgoVer: PHashAlgoVer, Hash: h1}})
	if lvl != PHashHit || dist > PHashHitMaxDist {
		t.Fatalf("expected resized variant PHashHit (<=5), got level=%d dist=%d", lvl, dist)
	}
	// Suspect range 6..10 test.
	flip8 := h1 ^ 0xFF
	lvl2, _, dist2 := MatchPHash(flip8, []PHashEntry{{ID: 1, AlgoVer: PHashAlgoVer, Hash: h1}})
	if lvl2 != PHashSuspect || dist2 != 8 {
		t.Fatalf("expected PHashSuspect at dist=8, got level=%d dist=%d", lvl2, dist2)
	}
}

func TestVLMDownscaleQuotaFailOpenAndCacheInvalidation(t *testing.T) {
	big := image.NewRGBA(image.Rect(0, 0, 1600, 900))
	scaled := DownscaleForVLM(big)
	if scaled.Bounds().Dx() > MaxVLMImageEdge || scaled.Bounds().Dy() > MaxVLMImageEdge {
		t.Fatalf("expected long edge <= %d, got %v", MaxVLMImageEdge, scaled.Bounds())
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"曰入伍仟有吱富宝就能做"}}]}`))
	}))
	defer srv.Close()

	client := NewVLMClient(srv.URL, "test-key", "test-model", 1)
	txt, err := client.ExtractText(context.Background(), -1001, 100, big)
	if err != nil || txt == "" {
		t.Fatalf("expected VLM OCR text, got %q err=%v", txt, err)
	}
	// Second call exceeds global daily quota=1 -> fail-open error.
	if _, err := client.ExtractText(context.Background(), -1001, 100, big); err == nil {
		t.Fatal("expected quota exhaustion error on second VLM call")
	}

	// Cache store & invalidation.
	cache := newMemImgCache()
	SaveCache(context.Background(), cache, "uniq123", CachedVerdict{Matched: true, Engine: "qr", Reason: "spam"})
	if cv, hit := LookupCache(context.Background(), cache, "uniq123"); !hit || !cv.Matched {
		t.Fatalf("expected cache hit, got %+v hit=%v", cv, hit)
	}
	InvalidateCache(context.Background(), cache, "uniq123")
	if _, hit := LookupCache(context.Background(), cache, "uniq123"); hit {
		t.Fatal("expected cache invalidated after undo")
	}

	SaveCaseUniqueID(context.Background(), cache, 42, "uniq42")
	if got := PopCaseUniqueID(context.Background(), cache, 42); got != "uniq42" {
		t.Fatalf("expected uniq42, got %q", got)
	}
	if got := PopCaseUniqueID(context.Background(), cache, 42); got != "" {
		t.Fatalf("expected empty after pop, got %q", got)
	}
}
