package imgscan

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/nfnt/resize"
)

const MaxVLMImageEdge = 768

// VLMClient calls an OpenAI-compatible Vision API (e.g., qwen-vl-ocr or gemini-3.1-flash-lite)
// after downscaling the image so the long edge is <= 768px.
type VLMClient struct {
	Endpoint    string
	APIKey      string
	Model       string
	Client      *http.Client
	Timeout     time.Duration
	GlobalDaily int // 0 means unlimited (per-group quota still enforced)

	mu        sync.Mutex
	day       string
	globalCnt int
	groupCnt  map[int64]int
}

func NewVLMClient(endpoint, apiKey, model string, globalDaily int) *VLMClient {
	return &VLMClient{
		Endpoint:    strings.TrimRight(endpoint, "/"),
		APIKey:      apiKey,
		Model:       model,
		GlobalDaily: globalDaily,
		Timeout:     10 * time.Second,
		Client:      &http.Client{Timeout: 12 * time.Second},
		groupCnt:    make(map[int64]int),
	}
}

func (v *VLMClient) Configured() bool {
	return v != nil && v.Endpoint != "" && v.APIKey != "" && v.Model != ""
}

func (v *VLMClient) allowQuota(groupID int64, groupLimit int) bool {
	if groupLimit <= 0 {
		groupLimit = 100
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	today := time.Now().UTC().Format("2006-01-02")
	if v.day != today {
		v.day = today
		v.globalCnt = 0
		v.groupCnt = make(map[int64]int)
	}
	if v.GlobalDaily > 0 && v.globalCnt >= v.GlobalDaily {
		return false
	}
	if v.groupCnt[groupID] >= groupLimit {
		return false
	}
	v.globalCnt++
	v.groupCnt[groupID]++
	return true
}

// DownscaleForVLM resizes img so its longest edge is <= MaxVLMImageEdge (768px).
func DownscaleForVLM(img image.Image) image.Image {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= MaxVLMImageEdge && h <= MaxVLMImageEdge {
		return img
	}
	if w >= h {
		return resize.Resize(MaxVLMImageEdge, 0, img, resize.Bilinear)
	}
	return resize.Resize(0, MaxVLMImageEdge, img, resize.Bilinear)
}

// ExtractText shrinks img to <= 768px, calls the Vision API, and returns extracted OCR text.
// Any quota/network/API error fails open by returning ("", err).
func (v *VLMClient) ExtractText(ctx context.Context, groupID int64, groupDailyQuota int, img image.Image) (string, error) {
	if !v.Configured() {
		return "", errors.New("vlm not configured")
	}
	if !v.allowQuota(groupID, groupDailyQuota) {
		return "", errors.New("vlm daily quota exhausted")
	}
	scaled := DownscaleForVLM(img)
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, scaled, &jpeg.Options{Quality: 80}); err != nil {
		return "", err
	}
	b64 := base64.StdEncoding.EncodeToString(jpg.Bytes())
	payload := map[string]any{
		"model": v.Model,
		"messages": []map[string]any{
			{
				"role": "user",
				"content": []map[string]any{
					{"type": "text", "text": "Extract all visible text, URLs, and contact handles from this image verbatim. Reply with plain text only."},
					{"type": "image_url", "image_url": map[string]string{"url": "data:image/jpeg;base64," + b64}},
				},
			},
		},
		"max_tokens": 300,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	timeout := v.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	endpoint := v.Endpoint
	if !strings.HasSuffix(endpoint, "/chat/completions") {
		endpoint += "/chat/completions"
	}
	req, err := http.NewRequestWithContext(callCtx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+v.APIKey)

	resp, err := v.Client.Do(req)
	if err != nil {
		return "", errors.New("vlm request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", errors.New("vlm http error")
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return "", errors.New("vlm parse error")
	}
	if len(out.Choices) == 0 {
		return "", nil
	}
	return strings.TrimSpace(out.Choices[0].Message.Content), nil
}
