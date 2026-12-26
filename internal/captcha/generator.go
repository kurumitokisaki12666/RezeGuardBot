package captcha

import (
	"bytes"
	"crypto/rand"
	"image"
	"image/color"
	"image/gif"
	"math/big"
)

// Alphabet excludes ambiguous glyphs (0/O, 1/I/L).
const Alphabet = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"

const (
	CodeLength = 6
	gifWidth   = 240
	gifHeight  = 90
	gifFrames  = 6
)

// 5x7 crisp bitmap glyphs for unambiguous uppercase alphanumeric characters.
var font5x7 = map[byte][7]string{
	'2': {"01110", "10001", "00001", "00110", "01000", "10000", "11111"},
	'3': {"11110", "00001", "00001", "01110", "00001", "00001", "11110"},
	'4': {"00010", "00110", "01010", "10010", "11111", "00010", "00010"},
	'5': {"11111", "10000", "11110", "00001", "00001", "10001", "01110"},
	'6': {"01110", "10000", "11110", "10001", "10001", "10001", "01110"},
	'7': {"11111", "00001", "00010", "00100", "01000", "01000", "01000"},
	'8': {"01110", "10001", "10001", "01110", "10001", "10001", "01110"},
	'9': {"01110", "10001", "10001", "01111", "00001", "00010", "01100"},
	'A': {"01110", "10001", "10001", "11111", "10001", "10001", "10001"},
	'B': {"11110", "10001", "10001", "11110", "10001", "10001", "11110"},
	'C': {"01110", "10001", "10000", "10000", "10000", "10001", "01110"},
	'D': {"11100", "10010", "10001", "10001", "10001", "10010", "11100"},
	'E': {"11111", "10000", "10000", "11110", "10000", "10000", "11111"},
	'F': {"11111", "10000", "10000", "11110", "10000", "10000", "10000"},
	'G': {"01110", "10001", "10000", "10111", "10001", "10001", "01110"},
	'H': {"10001", "10001", "10001", "11111", "10001", "10001", "10001"},
	'J': {"00111", "00010", "00010", "00010", "10010", "10010", "01100"},
	'K': {"10001", "10010", "10100", "11000", "10100", "10010", "10001"},
	'M': {"10001", "11011", "10101", "10101", "10001", "10001", "10001"},
	'N': {"10001", "11001", "10101", "10011", "10001", "10001", "10001"},
	'P': {"11110", "10001", "10001", "11110", "10000", "10000", "10000"},
	'Q': {"01110", "10001", "10001", "10001", "10101", "10010", "01101"},
	'R': {"11110", "10001", "10001", "11110", "10100", "10010", "10001"},
	'S': {"01111", "10000", "10000", "01110", "00001", "00001", "11110"},
	'T': {"11111", "00100", "00100", "00100", "00100", "00100", "00100"},
	'U': {"10001", "10001", "10001", "10001", "10001", "10001", "01110"},
	'V': {"10001", "10001", "10001", "10001", "10001", "01010", "00100"},
	'W': {"10001", "10001", "10001", "10101", "10101", "11011", "10001"},
	'X': {"10001", "10001", "01010", "00100", "01010", "10001", "10001"},
	'Y': {"10001", "10001", "01010", "00100", "00100", "00100", "00100"},
	'Z': {"11111", "00001", "00010", "00100", "01000", "10000", "11111"},
}

// Fixed palette for fast paletted GIF encoding with rich distinct colors.
var gifPalette = color.Palette{
	color.RGBA{R: 244, G: 246, B: 251, A: 255}, // 0: bg light
	color.RGBA{R: 224, G: 229, B: 240, A: 255}, // 1: subtle noise
	color.RGBA{R: 214, G: 48, B: 49, A: 255},   // 2: crimson
	color.RGBA{R: 9, G: 132, B: 227, A: 255},   // 3: blue
	color.RGBA{R: 0, G: 158, B: 115, A: 255},   // 4: emerald
	color.RGBA{R: 142, G: 68, B: 173, A: 255},  // 5: purple
	color.RGBA{R: 211, G: 84, B: 0, A: 255},    // 6: orange
	color.RGBA{R: 45, G: 52, B: 54, A: 255},    // 7: charcoal
	color.RGBA{R: 255, G: 118, B: 117, A: 255}, // 8: soft red noise/line
	color.RGBA{R: 116, G: 185, B: 255, A: 255}, // 9: soft blue noise/line
	color.RGBA{R: 85, G: 239, B: 196, A: 255},  // 10: soft mint noise/line
	color.RGBA{R: 162, G: 155, B: 254, A: 255}, // 11: soft violet noise/line
	color.RGBA{R: 253, G: 203, B: 110, A: 255}, // 12: soft amber noise/line
	color.RGBA{R: 223, G: 230, B: 233, A: 255}, // 13: soft gray occlusion
	color.RGBA{R: 178, G: 190, B: 195, A: 255}, // 14: mid gray occlusion
	color.RGBA{R: 24, G: 44, B: 97, A: 255},    // 15: deep navy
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

// RandomCode returns a cryptographically random 6-character code from Alphabet.
func RandomCode() string {
	b := make([]byte, CodeLength)
	for i := range b {
		b[i] = Alphabet[cryptoRandInt(len(Alphabet))]
	}
	return string(b)
}

// hiddenSetForFrame returns the 3 character indices hidden on frameIdx.
// Because the 3x3 option grid uses an even-parity 3-bit code per half (any two
// distinct halves differ in exactly 2 positions), revealing 2 bits of a half
// uniquely identifies it, and even an answer-independent 2+1 split leaks a
// unique minority bit on 1/3 of answers. Hiding one full half (3 chars) per
// frame guarantees 0 visible positions in that half and exactly 3 candidates
// remaining out of 9 on every frame, with zero side-channel from position,
// while every character stays visible in 3 of 6 frames (660ms per half).
func hiddenSetForFrame(frameIdx, startHalf int) [3]int {
	half := ((frameIdx / (gifFrames / 2)) + startHalf) % 2
	if half == 0 {
		return [3]int{0, 1, 2}
	}
	return [3]int{3, 4, 5}
}

// GenerateGIF creates a 6-character colored multi-frame animated GIF with per-frame
// displacement, colored noise, interference lines, and full-half temporal occlusion so
// a single frame screenshot cannot uniquely identify the 6-character answer.
func GenerateGIF(code string) ([]byte, error) {
	anim := &gif.GIF{LoopCount: 0}

	// Assign each character a distinct foreground color and base vertical offset.
	charColors := make([]uint8, len(code))
	baseDY := make([]int, len(code))
	baseScale := 5
	for i := range code {
		charColors[i] = uint8(2 + ((i + cryptoRandInt(5)) % 6))
		if i == 5 {
			charColors[i] = 15 // deep navy option for contrast
		}
		baseDY[i] = 24 + cryptoRandInt(14)
	}
	startHalf := cryptoRandInt(2)

	// Each frame hides one full 3-character half (alternating halves across the 6 frames).
	for frameIdx := 0; frameIdx < gifFrames; frameIdx++ {
		img := image.NewPaletted(image.Rect(0, 0, gifWidth, gifHeight), gifPalette)
		// Background fill (index 0).
		for i := range img.Pix {
			img.Pix[i] = 0
		}

		// Colored background noise speckles.
		for n := 0; n < 320; n++ {
			x := cryptoRandInt(gifWidth)
			y := cryptoRandInt(gifHeight)
			img.SetColorIndex(x, y, uint8(8+cryptoRandInt(6)))
		}

		// Crossing colored interference lines.
		for l := 0; l < 4; l++ {
			x0, y0 := cryptoRandInt(gifWidth), cryptoRandInt(gifHeight)
			x1, y1 := cryptoRandInt(gifWidth), cryptoRandInt(gifHeight)
			drawLine(img, x0, y0, x1, y1, uint8(8+cryptoRandInt(5)), 1+cryptoRandInt(2))
		}

		hidden := hiddenSetForFrame(frameIdx, startHalf)

		for i := 0; i < len(code); i++ {
			ch := code[i]
			glyph, ok := font5x7[ch]
			if !ok {
				continue
			}
			// Slight per-frame jitter.
			jitterX := cryptoRandInt(5) - 2
			jitterY := cryptoRandInt(7) - 3
			xBase := 14 + i*36 + jitterX
			yBase := baseDY[i] + jitterY
			shear := cryptoRandInt(3) - 1 // -1, 0, or 1
			colIdx := charColors[i]

			if i == hidden[0] || i == hidden[1] || i == hidden[2] {
				// Skip glyph strokes completely and fill the entire slot with a gray block + crossing lines.
				drawFilledRect(img, xBase-2, yBase-1, xBase+29, yBase+36, uint8(13+cryptoRandInt(2)))
				drawLine(img, xBase-2, yBase, xBase+28, yBase+35, uint8(8+cryptoRandInt(5)), 3)
				drawLine(img, xBase-2, yBase+35, xBase+28, yBase, uint8(8+cryptoRandInt(5)), 3)
				continue
			}

			for row, bits := range glyph {
				for col := 0; col < len(bits); col++ {
					if bits[col] != '1' {
						continue
					}
					px := xBase + col*baseScale + (row-3)*shear/2
					py := yBase + row*baseScale
					drawFilledRect(img, px, py, px+baseScale, py+baseScale, colIdx)
				}
			}
		}

		// Foreground light interference line.
		drawLine(img, 0, cryptoRandInt(gifHeight), gifWidth-1, cryptoRandInt(gifHeight), uint8(8+cryptoRandInt(5)), 1)

		anim.Image = append(anim.Image, img)
		anim.Delay = append(anim.Delay, 22) // 220ms per frame (~1.32s full cycle)
		anim.Disposal = append(anim.Disposal, gif.DisposalNone)
	}

	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, anim); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func drawFilledRect(img *image.Paletted, x0, y0, x1, y1 int, col uint8) {
	b := img.Bounds()
	if x0 < b.Min.X {
		x0 = b.Min.X
	}
	if y0 < b.Min.Y {
		y0 = b.Min.Y
	}
	if x1 > b.Max.X {
		x1 = b.Max.X
	}
	if y1 > b.Max.Y {
		y1 = b.Max.Y
	}
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			img.SetColorIndex(x, y, col)
		}
	}
}

func drawLine(img *image.Paletted, x0, y0, x1, y1 int, col uint8, thickness int) {
	dx := absInt(x1 - x0)
	dy := -absInt(y1 - y0)
	sx := -1
	if x0 < x1 {
		sx = 1
	}
	sy := -1
	if y0 < y1 {
		sy = 1
	}
	err := dx + dy
	for {
		drawFilledRect(img, x0, y0, x0+thickness, y0+thickness, col)
		if x0 == x1 && y0 == y1 {
			break
		}
		e2 := 2 * err
		if e2 >= dy {
			err += dy
			x0 += sx
		}
		if e2 <= dx {
			err += dx
			y0 += sy
		}
	}
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
