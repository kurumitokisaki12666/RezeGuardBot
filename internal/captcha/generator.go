package captcha

import (
	"bytes"
	"crypto/rand"
	"image"
	"image/color"
	"image/gif"
	"math"
	"math/big"
	"strings"
)

// Unified 6-character alphabet: unambiguous digits, letters, and symbols.
const (
	Digits   = "2346789"
	Letters  = "AEFHKMPRTY"
	Symbols  = "#?*@"
	Alphabet = Digits + Letters + Symbols
)

const (
	CodeLength   = 6
	gifWidth     = 268 // 6*38 + 40
	gifHeight    = 104
	gifFrames    = 16
	gifDelayCS   = 12 // 120ms per frame
	slotStepX    = 38
	slotOriginX  = 39
	slotOriginY  = 52
	occlHalfW    = 13 // 27px wide block on 38px pitch => >= 9px gap with +-1px jitter
	occlHalfH    = 18
	minOcclGapPx = 4
)

type strokePt struct{ x, y int }

// strokeGlyphs defines clean vector strokes for each character in Alphabet
// inside a 24x36 logical cell centered at (12, 18).
var strokeGlyphs = map[byte][][]strokePt{
	'2': {{{2, 8}, {7, 2}, {17, 1}, {22, 7}, {20, 16}, {3, 35}, {23, 35}}},
	'3': {{{2, 4}, {10, 1}, {19, 2}, {22, 8}, {19, 15}, {11, 17}, {20, 20}, {23, 27}, {19, 34}, {10, 35}, {2, 31}}},
	'4': {{{17, 35}, {17, 1}, {1, 24}, {23, 24}}},
	'6': {{{20, 3}, {14, 1}, {7, 4}, {2, 13}, {2, 26}, {6, 34}, {14, 35}, {21, 31}, {22, 24}, {18, 17}, {10, 16}, {2, 21}}},
	'7': {{{1, 2}, {23, 2}, {8, 35}}},
	'8': {{{12, 17}, {4, 13}, {3, 7}, {8, 1}, {16, 1}, {21, 7}, {20, 13}, {12, 17}, {3, 23}, {2, 30}, {8, 35}, {16, 35}, {22, 30}, {21, 23}, {12, 17}}},
	'9': {{{22, 16}, {15, 21}, {7, 20}, {2, 13}, {3, 6}, {9, 1}, {17, 1}, {22, 8}, {22, 23}, {17, 33}, {9, 35}, {3, 32}}},
	'A': {{{1, 35}, {12, 1}, {23, 35}}, {{5, 23}, {19, 23}}},
	'E': {{{22, 2}, {3, 2}, {3, 34}, {22, 34}}, {{3, 18}, {18, 18}}},
	'F': {{{22, 2}, {3, 2}, {3, 35}}, {{3, 18}, {18, 18}}},
	'H': {{{2, 1}, {2, 35}}, {{22, 1}, {22, 35}}, {{2, 18}, {22, 18}}},
	'K': {{{2, 1}, {2, 35}}, {{22, 2}, {3, 20}}, {{10, 14}, {23, 35}}},
	'M': {{{1, 35}, {1, 1}, {12, 19}, {23, 1}, {23, 35}}},
	'P': {{{2, 35}, {2, 1}, {16, 1}, {22, 6}, {22, 14}, {16, 19}, {2, 19}}},
	'R': {{{2, 35}, {2, 1}, {16, 1}, {22, 6}, {22, 14}, {16, 19}, {2, 19}}, {{11, 19}, {23, 35}}},
	'T': {{{1, 2}, {23, 2}}, {{12, 2}, {12, 35}}},
	'Y': {{{1, 1}, {12, 18}, {23, 1}}, {{12, 18}, {12, 35}}},
	'#': {{{8, 2}, {4, 34}}, {{20, 2}, {16, 34}}, {{1, 12}, {23, 12}}, {{1, 24}, {23, 24}}},
	'?': {{{3, 8}, {8, 2}, {16, 2}, {21, 7}, {20, 13}, {12, 20}, {12, 24}}, {{12, 33}, {12, 35}}},
	'*': {{{12, 3}, {12, 33}}, {{2, 10}, {22, 26}}, {{2, 26}, {22, 10}}},
	'@': {{{20, 33}, {12, 35}, {4, 31}, {0, 22}, {1, 11}, {6, 3}, {15, 1}, {23, 6}, {25, 16}, {23, 24}, {18, 24}, {18, 12}, {11, 11}, {7, 17}, {8, 23}, {13, 24}, {18, 19}}},
}

// High-contrast light-background palette matching the unified rendering spec.
var unifiedPalette = color.Palette{
	color.RGBA{R: 249, G: 250, B: 255, A: 255}, // 0: crisp light canvas
	color.RGBA{R: 28, G: 62, B: 162, A: 255},   // 1: cobalt
	color.RGBA{R: 143, G: 29, B: 100, A: 255},  // 2: plum
	color.RGBA{R: 0, G: 100, B: 98, A: 255},    // 3: teal
	color.RGBA{R: 103, G: 45, B: 175, A: 255},  // 4: indigo
	color.RGBA{R: 170, G: 57, B: 20, A: 255},   // 5: rust
	color.RGBA{R: 11, G: 79, B: 135, A: 255},   // 6: slate blue
}

func cryptoRandInt(n int) int {
	if n <= 1 {
		return 0
	}
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		return 0
	}
	return int(v.Int64())
}

// RandomCode returns a cryptographically random 6-character code containing at
// least one digit, one letter, and one symbol from the unified alphabet.
func RandomCode() string {
	groups := [CodeLength]string{Digits, Letters, Symbols, Alphabet, Alphabet, Alphabet}
	// Shuffle slot assignments so character categories appear in random order.
	for i := len(groups) - 1; i > 0; i-- {
		j := cryptoRandInt(i + 1)
		groups[i], groups[j] = groups[j], groups[i]
	}
	b := make([]byte, CodeLength)
	for i, g := range groups {
		b[i] = g[cryptoRandInt(len(g))]
	}
	return string(b)
}

// safeSlotsForHalf finds the two positions in a 3-character half where answer
// matches at least one other distinct half in opts, plus the remaining minority slot.
// Showing only a safe slot always yields uniform 1/2 posterior over 2 matching halves.
func safeSlotsForHalf(opts []string, answer string, offset int) (safe [2]int, minority int) {
	ansHalf := answer[offset : offset+HalfLength]
	seen := make(map[string]bool, GridColumns)
	unique := make([]string, 0, GridColumns)
	for _, o := range opts {
		if len(o) != CodeLength {
			continue
		}
		h := o[offset : offset+HalfLength]
		if !seen[h] {
			seen[h] = true
			unique = append(unique, h)
		}
	}
	if len(unique) != GridColumns {
		return [2]int{0, 1}, 2
	}
	k := 0
	for pos := 0; pos < HalfLength; pos++ {
		hits := 0
		for _, h := range unique {
			if h[pos] == ansHalf[pos] {
				hits++
			}
		}
		if hits >= 2 && k < 2 {
			safe[k] = pos
			k++
		} else {
			minority = pos
		}
	}
	return safe, minority
}

// buildOcclusionSchedule generates 16 frames of 3 independent hidden character slots.
// Every 2-frame pair alternates between (left 2 hidden + right 1 hidden) and
// (left 1 hidden + right 2 hidden). In the 2-hidden half, only a safe even-parity
// position is shown, so every frame leaves exactly 2 indistinguishable candidates
// out of 9 (zero single-frame deduction, uniform 50/50 posterior) while covering all
// 6 positions and showing every character in >= 6 of 16 frames.
func buildOcclusionSchedule(opts []string, answer string, startPhase int) [gifFrames][3]int {
	leftSafe, leftMin := safeSlotsForHalf(opts, answer, 0)
	rightSafe, rightMin := safeSlotsForHalf(opts, answer, HalfLength)
	leftSingle := [4]int{(leftMin + 1) % 3, (leftMin + 2) % 3, leftMin, (leftMin + 1) % 3}
	rightSingle := [4]int{(rightMin + 1) % 3, (rightMin + 2) % 3, rightMin, (rightMin + 1) % 3}

	var sched [gifFrames][3]int
	pairs := gifFrames / 2
	for pair := 0; pair < pairs; pair++ {
		step := (pair + startPhase) % pairs
		round := step / 2
		var hidden [3]int
		if step%2 == 0 {
			showL := leftSafe[round%2]
			idx := 0
			for p := 0; p < HalfLength; p++ {
				if p != showL {
					hidden[idx] = p
					idx++
				}
			}
			hidden[2] = HalfLength + rightSingle[round%4]
		} else {
			hidden[0] = leftSingle[round%4]
			showR := rightSafe[round%2]
			idx := 1
			for p := 0; p < HalfLength; p++ {
				if p != showR {
					hidden[idx] = HalfLength + p
					idx++
				}
			}
		}
		sched[pair*2] = hidden
		sched[pair*2+1] = hidden
	}
	return sched
}

// occlusionBlockRect returns the inclusive pixel bounds of one independent
// single-character occlusion block centered at (cx, cy).
func occlusionBlockRect(cx, cy int) (x0, y0, x1, y1 int) {
	return cx - occlHalfW, cy - occlHalfH, cx + occlHalfW, cy + occlHalfH
}

func paintOcclusionBlock(img *image.Paletted, cx, cy int) {
	x0, y0, x1, y1 := occlusionBlockRect(cx, cy)
	for x := x0; x <= x1; x++ {
		img.SetColorIndex(x, y0, 1)
		img.SetColorIndex(x, y1, 1)
		img.SetColorIndex(x, cy, 1)
		if (x-x0)%4 == 0 {
			for y := y0 + 2; y <= y1-2; y += 4 {
				img.SetColorIndex(x, y, 1)
			}
		}
	}
	for y := y0; y <= y1; y++ {
		img.SetColorIndex(x0, y, 1)
		img.SetColorIndex(x1, y, 1)
		frac := float64(y-y0) / float64(y1-y0)
		d1 := x0 + int(math.Round(frac*float64(x1-x0)))
		d2 := x1 - int(math.Round(frac*float64(x1-x0)))
		img.SetColorIndex(d1, y, 1)
		img.SetColorIndex(d2, y, 1)
		if d1+1 <= x1 {
			img.SetColorIndex(d1+1, y, 1)
		}
		if d2-1 >= x0 {
			img.SetColorIndex(d2-1, y, 1)
		}
	}
}

// applyWaveColorsAndSlits recolors the entire ink layer in moving horizontal waves
// and cuts 4 drifting narrow slits through the frame so masks and glyphs share one palette.
func applyWaveColorsAndSlits(img *image.Paletted, phaseRad float64, seed int) {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	nInks := len(unifiedPalette) - 1
	for y := 0; y < h; y++ {
		shift := seed + int(13*math.Sin(float64(y)/12+phaseRad))
		for x := 0; x < w; x++ {
			off := y*img.Stride + x
			if img.Pix[off] != 0 {
				img.Pix[off] = 1 + uint8(((x+shift+20)/29)%nInks)
			}
		}
	}
	for s := 0; s < 4; s++ {
		base := float64(w) * (phaseRad/(2*math.Pi) + float64(s)/4)
		for y := 0; y < h; y++ {
			x := int(base+float64(y)*0.32+6*math.Sin(phaseRad*2+float64(y)/15+float64(s))) + seed + w
			for d := 0; d < 4; d++ {
				img.SetColorIndex((x+d)%w, y, 0)
			}
		}
	}
}

// GenerateGIF creates a unified 268x104, 16-frame (120ms/frame, infinite loop)
// animated GIF for code with an internally generated even-parity 3x3 option set.
func GenerateGIF(code string) ([]byte, error) {
	opts := GenerateOptions(code)
	return GenerateGIFWithOptions(code, opts)
}

// GenerateGIFWithOptions renders the unified 268x104 animated GIF synchronized with opts
// so every single frame guarantees at least 2 indistinguishable candidates out of 9.
func GenerateGIFWithOptions(code string, opts []string) ([]byte, error) {
	if len(code) != CodeLength {
		code = RandomCode()
	}
	if len(opts) != GridOptionCount {
		opts = GenerateOptions(code)
	}
	bounds := image.Rect(0, 0, gifWidth, gifHeight)

	type charPose struct {
		cx, cy int
		angle  float64
	}
	poses := make([]charPose, CodeLength)
	for i := 0; i < CodeLength; i++ {
		deg := cryptoRandInt(61) - 30
		if strings.IndexByte(Symbols, code[i]) >= 0 {
			deg /= 2
		}
		poses[i] = charPose{
			cx:    slotOriginX + slotStepX*i + cryptoRandInt(3) - 1,
			cy:    slotOriginY + cryptoRandInt(11) - 5,
			angle: float64(deg) * math.Pi / 180,
		}
	}

	type orbitRing struct{ x, y, r int }
	var rings [6]orbitRing
	for i := range rings {
		rings[i] = orbitRing{
			x: (i*gifWidth + cryptoRandInt(gifWidth)) / 6,
			y: 12 + cryptoRandInt(72),
			r: 5 + cryptoRandInt(9),
		}
	}

	ampX := 3.2 + float64(cryptoRandInt(61))/100
	ampY := 3.8 + float64(cryptoRandInt(71))/100
	basePhase := float64(cryptoRandInt(628)) / 100
	waveSeed := cryptoRandInt(gifWidth)
	startPhase := cryptoRandInt(gifFrames / 2)
	sched := buildOcclusionSchedule(opts, code, startPhase)

	anim := &gif.GIF{LoopCount: 0}
	for f := 0; f < gifFrames; f++ {
		hidden := sched[f]
		layer := image.NewPaletted(bounds, unifiedPalette)
		for i := 0; i < CodeLength; i++ {
			pose := poses[i]
			if i == hidden[0] || i == hidden[1] || i == hidden[2] {
				paintOcclusionBlock(layer, pose.cx, pose.cy)
				continue
			}
			sinA, cosA := math.Sincos(pose.angle)
			for _, poly := range strokeGlyphs[code[i]] {
				for k := 1; k < len(poly); k++ {
					p0, p1 := poly[k-1], poly[k]
					dx0, dy0 := float64(p0.x-12), float64(p0.y-18)
					dx1, dy1 := float64(p1.x-12), float64(p1.y-18)
					x0 := pose.cx + int(math.Round(cosA*dx0-sinA*dy0))
					y0 := pose.cy + int(math.Round(sinA*dx0+cosA*dy0))
					x1 := pose.cx + int(math.Round(cosA*dx1-sinA*dy1))
					y1 := pose.cy + int(math.Round(sinA*dx1+cosA*dy1))
					drawRoundStroke(layer, x0, y0, x1, y1, 5)
				}
			}
		}

		frame := image.NewPaletted(bounds, unifiedPalette)
		t := 2 * math.Pi * float64(f) / gifFrames
		shiftX := make([]int, gifHeight)
		for y := 0; y < gifHeight; y++ {
			shiftX[y] = int(math.Round(ampX * math.Sin(float64(y)/13+basePhase+0.65*math.Sin(t))))
		}
		for x := 0; x < gifWidth; x++ {
			shiftY := int(math.Round(ampY * math.Sin(float64(x)/16+basePhase+0.7*math.Cos(t))))
			for y := 0; y < gifHeight; y++ {
				frame.SetColorIndex(x, y, layer.ColorIndexAt(x+shiftX[y], y+shiftY))
			}
		}

		// Three drifting sinusoidal noise waves.
		for w := 0; w < 3; w++ {
			prevY := 0
			for x := 0; x < gifWidth; x++ {
				y := 26 + 26*w + int(13*math.Sin(float64(x)/(26+float64(w)*4)+basePhase+float64(w)*2+t))
				if x > 0 {
					drawRoundStroke(frame, x-1, prevY, x, y, 2)
				}
				prevY = y
			}
		}

		// Six orbiting noise rings.
		for i, rg := range rings {
			ang := t + float64(i)
			rcx := rg.x + int(12*math.Cos(ang))
			rcy := rg.y + int(11*math.Sin(ang))
			for step := 0; step < 100; step++ {
				s, c := math.Sincos(float64(step) * math.Pi / 50)
				frame.SetColorIndex(rcx+int(math.Round(c*float64(rg.r))), rcy+int(math.Round(s*float64(rg.r))), 1)
			}
		}

		// Seven short random dash strokes.
		for d := 0; d < 7; d++ {
			x := cryptoRandInt(gifWidth-32) + 16
			y := 16 + cryptoRandInt(gifHeight-32)
			s, c := math.Sincos(float64(cryptoRandInt(314)) / 100)
			span := float64(8 + cryptoRandInt(9))
			drawRoundStroke(frame, x, y, x+int(math.Round(span*c)), y+int(math.Round(span*s)), 2)
		}

		applyWaveColorsAndSlits(frame, t, waveSeed)
		anim.Image = append(anim.Image, frame)
		anim.Delay = append(anim.Delay, gifDelayCS)
	}

	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, anim); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func drawRoundStroke(img *image.Paletted, x0, y0, x1, y1, width int) {
	steps := max(1, absInt(x1-x0), absInt(y1-y0))
	half := width / 2
	radiusSq := width * width / 4
	for i := 0; i <= steps; i++ {
		px := x0 + (x1-x0)*i/steps
		py := y0 + (y1-y0)*i/steps
		for dy := 0; dy < width; dy++ {
			for dx := 0; dx < width; dx++ {
				if width > 2 && (dx-half)*(dx-half)+(dy-half)*(dy-half) > radiusSq {
					continue
				}
				img.SetColorIndex(px+dx-half, py+dy-half, 1)
			}
		}
	}
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
