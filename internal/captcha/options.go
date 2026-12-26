package captcha

import "math/rand/v2"

const (
	GridOptionCount = 9
	GridColumns     = 3
	HalfLength      = CodeLength / 2
	MinHammingDist  = 2
)

// confusablePairs lists visually close glyph pairs to keep out of the same slot
// within Reze's alphabet (0/O and 1/I/L are already excluded from Alphabet).
var confusablePairs = map[[2]byte]bool{
	{'E', 'F'}: true,
	{'P', 'R'}: true,
	{'B', '8'}: true,
	{'G', '6'}: true,
	{'S', '5'}: true,
	{'Z', '2'}: true,
	{'U', 'V'}: true,
	{'C', 'G'}: true,
	{'M', 'W'}: true,
}

func isConfusable(a, b byte) bool {
	if a > b {
		a, b = b, a
	}
	return confusablePairs[[2]byte{a, b}]
}

// HammingDistance returns the number of differing byte positions between two equal-length strings.
func HammingDistance(a, b string) int {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	diff := absInt(len(a) - len(b))
	for i := 0; i < n; i++ {
		if a[i] != b[i] {
			diff++
		}
	}
	return diff
}

func pickAlternateGlyph(primary byte) byte {
	candidates := make([]byte, 0, len(Alphabet))
	for i := 0; i < len(Alphabet); i++ {
		c := Alphabet[i]
		if c != primary && !isConfusable(primary, c) {
			candidates = append(candidates, c)
		}
	}
	if len(candidates) == 0 {
		for i := 0; i < len(Alphabet); i++ {
			if Alphabet[i] != primary {
				return Alphabet[i]
			}
		}
		return primary
	}
	return candidates[cryptoRandInt(len(candidates))]
}

// buildEvenParityHalves generates 3 distinct 3-character halves from a target half
// and per-position alternate glyphs using even-parity bit masks:
// 000 (the target half itself) plus 2 randomly chosen from {011, 101, 110}.
// Because the 4 even-parity patterns form a linear code, any two distinct halves
// differ in exactly 2 positions.
func buildEvenParityHalves(primary, alt [HalfLength]byte) [GridColumns]string {
	nonzero := [3]int{0b011, 0b101, 0b110}
	rand.Shuffle(len(nonzero), func(i, j int) { nonzero[i], nonzero[j] = nonzero[j], nonzero[i] })
	masks := [GridColumns]int{0b000, nonzero[0], nonzero[1]}
	rand.Shuffle(len(masks), func(i, j int) { masks[i], masks[j] = masks[j], masks[i] })

	var out [GridColumns]string
	for k, mask := range masks {
		var buf [HalfLength]byte
		for pos := 0; pos < HalfLength; pos++ {
			if (mask>>pos)&1 == 0 {
				buf[pos] = primary[pos]
			} else {
				buf[pos] = alt[pos]
			}
		}
		out[k] = string(buf[:])
	}
	return out
}

// hasUnmixedLine reports whether any row or column contains a full identical
// 3-character prefix group or a full identical 3-character suffix group.
func hasUnmixedLine(opts []string) bool {
	if len(opts) != GridOptionCount {
		return false
	}
	allSame := func(a, b, c string) bool { return a == b && b == c }
	for i := 0; i < GridColumns; i++ {
		r := i * GridColumns
		if allSame(opts[r][:HalfLength], opts[r+1][:HalfLength], opts[r+2][:HalfLength]) ||
			allSame(opts[r][HalfLength:], opts[r+1][HalfLength:], opts[r+2][HalfLength:]) {
			return true
		}
		if allSame(opts[i][:HalfLength], opts[i+GridColumns][:HalfLength], opts[i+2*GridColumns][:HalfLength]) ||
			allSame(opts[i][HalfLength:], opts[i+GridColumns][HalfLength:], opts[i+2*GridColumns][HalfLength:]) {
			return true
		}
	}
	return false
}

func pickGlyphPairFrom(pool string) (byte, byte) {
	b := []byte(pool)
	rand.Shuffle(len(b), func(i, j int) { b[i], b[j] = b[j], b[i] })
	first := b[0]
	for _, cand := range b[1:] {
		if cand != first && !isConfusable(first, cand) {
			return first, cand
		}
	}
	return first, b[1]
}

// NewGroupedChallenge builds a unified 6-char challenge whose 6 positions are
// drawn from shuffled category pools {Digits, Letters, Symbols, Alphabet, Alphabet, Alphabet}.
// Every position uses 2 distinct non-confusable glyphs; the 9 options form the
// Cartesian product of 3 even-parity prefixes and 3 even-parity suffixes with
// no complete prefix or suffix group on any row or column.
func NewGroupedChallenge() (string, []string) {
	pools := [CodeLength]string{Digits, Letters, Symbols, Alphabet, Alphabet, Alphabet}
	rand.Shuffle(len(pools), func(i, j int) { pools[i], pools[j] = pools[j], pools[i] })

	var leftA, leftB [HalfLength]byte
	var rightA, rightB [HalfLength]byte
	for i := 0; i < HalfLength; i++ {
		leftA[i], leftB[i] = pickGlyphPairFrom(pools[i])
		rightA[i], rightB[i] = pickGlyphPairFrom(pools[HalfLength+i])
	}

	prefixes := buildEvenParityHalves(leftA, leftB)
	suffixes := buildEvenParityHalves(rightA, rightB)
	opts := make([]string, 0, GridOptionCount)
	for _, p := range prefixes {
		for _, s := range suffixes {
			opts = append(opts, p+s)
		}
	}
	for attempt := 0; attempt < 256; attempt++ {
		rand.Shuffle(len(opts), func(i, j int) { opts[i], opts[j] = opts[j], opts[i] })
		if !hasUnmixedLine(opts) {
			break
		}
	}
	return opts[cryptoRandInt(len(opts))], opts
}

// GenerateOptions creates 9 shuffled candidate strings formed as the Cartesian product
// of 3 even-parity prefixes and 3 even-parity suffixes:
//   - each position uses 2 distinct non-confusable glyphs;
//   - every 3-char prefix and every 3-char suffix appears exactly 3 times;
//   - every pair (i, j) satisfies HammingDistance(opts[i], opts[j]) >= 2;
//   - no row or column holds a complete identical prefix group or suffix group;
//   - answer is guaranteed to be included at a random grid position.
func GenerateOptions(answer string) []string {
	if len(answer) != CodeLength {
		answer = RandomCode()
	}
	var leftPrimary, leftAlt [HalfLength]byte
	var rightPrimary, rightAlt [HalfLength]byte
	for i := 0; i < HalfLength; i++ {
		leftPrimary[i] = answer[i]
		leftAlt[i] = pickAlternateGlyph(answer[i])
		rightPrimary[i] = answer[HalfLength+i]
		rightAlt[i] = pickAlternateGlyph(answer[HalfLength+i])
	}

	prefixes := buildEvenParityHalves(leftPrimary, leftAlt)
	suffixes := buildEvenParityHalves(rightPrimary, rightAlt)

	opts := make([]string, 0, GridOptionCount)
	for _, p := range prefixes {
		for _, s := range suffixes {
			opts = append(opts, p+s)
		}
	}

	for attempt := 0; attempt < 256; attempt++ {
		rand.Shuffle(len(opts), func(i, j int) { opts[i], opts[j] = opts[j], opts[i] })
		if !hasUnmixedLine(opts) {
			break
		}
	}
	return opts
}
