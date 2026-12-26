package captcha

import (
	"context"
	"sync/atomic"
	"time"
)

const DefaultPoolDepth = 100

// Challenge is a ready-to-send 6-char animated GIF + 9-option grid challenge.
type Challenge struct {
	Answer  string
	Options []string
	GIF     []byte
}

// Pool pre-generates animated GIF captcha challenges asynchronously so raids
// do not block join handling or saturate CPU.
type Pool struct {
	ch       chan Challenge
	depth    int
	fallback chan struct{} // rate-limits on-demand generation when pool is empty

	generated  atomic.Int64
	fallbacks  atomic.Int64
	totalGenMs atomic.Int64
}

func NewPool(depth int) *Pool {
	if depth <= 0 {
		depth = DefaultPoolDepth
	}
	return &Pool{
		ch:       make(chan Challenge, depth),
		depth:    depth,
		fallback: make(chan struct{}, 4),
	}
}

// Start launches background workers that keep the pool filled.
func (p *Pool) Start(ctx context.Context) {
	go func() {
		for {
			c, err := p.buildOne()
			if err != nil {
				select {
				case <-ctx.Done():
					return
				case <-time.After(100 * time.Millisecond):
					continue
				}
			}
			select {
			case p.ch <- c:
			case <-ctx.Done():
				return
			}
		}
	}()
}

// Acquire returns a pre-generated Challenge immediately if available, or
// generates one on-demand under a bounded concurrency limiter.
func (p *Pool) Acquire(ctx context.Context) (Challenge, error) {
	if p == nil {
		return buildChallenge()
	}
	select {
	case c := <-p.ch:
		return c, nil
	default:
	}
	p.fallbacks.Add(1)
	select {
	case p.fallback <- struct{}{}:
		defer func() { <-p.fallback }()
		return p.buildOne()
	case c := <-p.ch:
		return c, nil
	case <-ctx.Done():
		return Challenge{}, ctx.Err()
	}
}

func (p *Pool) buildOne() (Challenge, error) {
	start := time.Now()
	c, err := buildChallenge()
	if err == nil {
		p.generated.Add(1)
		p.totalGenMs.Add(time.Since(start).Milliseconds())
	}
	return c, err
}

func buildChallenge() (Challenge, error) {
	answer := RandomCode()
	opts := GenerateOptions(answer)
	gifBytes, err := GenerateGIF(answer)
	if err != nil {
		return Challenge{}, err
	}
	return Challenge{
		Answer:  answer,
		Options: opts,
		GIF:     gifBytes,
	}, nil
}

// PoolStats reports current pool health and generation cost metrics.
type PoolStats struct {
	Depth     int
	Capacity  int
	Generated int64
	Fallbacks int64
	AvgGenMs  float64
}

func (p *Pool) Stats() PoolStats {
	if p == nil {
		return PoolStats{}
	}
	gen := p.generated.Load()
	var avg float64
	if gen > 0 {
		avg = float64(p.totalGenMs.Load()) / float64(gen)
	}
	return PoolStats{
		Depth:     len(p.ch),
		Capacity:  p.depth,
		Generated: gen,
		Fallbacks: p.fallbacks.Load(),
		AvgGenMs:  avg,
	}
}
