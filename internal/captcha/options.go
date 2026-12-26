package captcha

import "math/rand/v2"

const (
	GridOptionCount = 9
	MinHammingDist  = 2
	maxEdgeCluster  = 2 // At most 2 options share the same first char or same last char.
)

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

// GenerateOptions creates 9 shuffled candidate strings (1 correct + 8 distractors) such that:
//   - every pair (i, j) satisfies HammingDistance(opts[i], opts[j]) >= 2;
//   - identical first-character and last-character clusters are broken up (<= 2 per char).
func GenerateOptions(answer string) []string {
	opts := make([]string, 0, GridOptionCount)
	opts = append(opts, answer)

	firstCount := map[byte]int{answer[0]: 1}
	lastCount := map[byte]int{answer[len(answer)-1]: 1}

	fits := func(cand string) bool {
		if firstCount[cand[0]] >= maxEdgeCluster {
			return false
		}
		if lastCount[cand[len(cand)-1]] >= maxEdgeCluster {
			return false
		}
		for _, existing := range opts {
			if HammingDistance(cand, existing) < MinHammingDist {
				return false
			}
		}
		return true
	}

	// First pass: generate near-miss distractors (2-4 positions changed from answer)
	// so OCR/scripts can't trivially spot the answer by outlier similarity.
	for attempt := 0; len(opts) < GridOptionCount && attempt < 2000; attempt++ {
		b := []byte(answer)
		flips := 2 + cryptoRandInt(3) // 2, 3, or 4 chars mutated
		positions := rand.Perm(len(b))
		for k := 0; k < flips; k++ {
			pos := positions[k]
			orig := b[pos]
			for {
				c := Alphabet[cryptoRandInt(len(Alphabet))]
				if c != orig {
					b[pos] = c
					break
				}
			}
		}
		cand := string(b)
		if fits(cand) {
			opts = append(opts, cand)
			firstCount[cand[0]]++
			lastCount[cand[len(cand)-1]]++
		}
	}

	// Fallback pass: fully random candidates still satisfying constraints.
	for attempt := 0; len(opts) < GridOptionCount && attempt < 4000; attempt++ {
		cand := RandomCode()
		if fits(cand) {
			opts = append(opts, cand)
			firstCount[cand[0]]++
			lastCount[cand[len(cand)-1]]++
		}
	}

	rand.Shuffle(len(opts), func(i, j int) { opts[i], opts[j] = opts[j], opts[i] })
	return opts
}
