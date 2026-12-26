package imgscan

import (
	"image"
	"math/bits"

	"github.com/corona10/goimagehash"
)

const (
	PHashAlgoVer     = "phash-v1"
	PHashHitMaxDist  = 5  // <= 5: strong duplicate spam image match
	PHashSuspMaxDist = 10 // 6-10: suspect signal only, never direct permanent ban
)

type PHashEntry struct {
	ID      int64
	GroupID int64
	AlgoVer string
	Hash    uint64
}

type PHashLevel int

const (
	PHashNone PHashLevel = iota
	PHashSuspect
	PHashHit
)

// ComputePHash calculates a 64-bit perceptual hash using corona10/goimagehash (BSD-2-Clause).
func ComputePHash(img image.Image) (uint64, error) {
	h, err := goimagehash.PerceptionHash(img)
	if err != nil {
		return 0, err
	}
	return h.GetHash(), nil
}

// HammingDistance64 returns the bit distance between two 64-bit perceptual hashes.
func HammingDistance64(a, b uint64) int {
	return bits.OnesCount64(a ^ b)
}

// MatchPHash compares hash against known spam hashes of the same algo version.
// Distance <= 5 returns PHashHit; 6..10 returns PHashSuspect; >10 returns PHashNone.
func MatchPHash(hash uint64, known []PHashEntry) (level PHashLevel, matched PHashEntry, dist int) {
	bestDist := 65
	for _, entry := range known {
		if entry.AlgoVer != "" && entry.AlgoVer != PHashAlgoVer {
			continue
		}
		d := HammingDistance64(hash, entry.Hash)
		if d < bestDist {
			bestDist = d
			matched = entry
		}
	}
	if bestDist <= PHashHitMaxDist {
		return PHashHit, matched, bestDist
	}
	if bestDist <= PHashSuspMaxDist {
		return PHashSuspect, matched, bestDist
	}
	return PHashNone, PHashEntry{}, bestDist
}
