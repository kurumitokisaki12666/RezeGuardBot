package imgscan

import (
	"context"
)

// WorkerPool runs 2-4 bounded concurrent image scan jobs without blocking update polling.
type WorkerPool struct {
	sem chan struct{}
}

func NewWorkerPool(concurrency int) *WorkerPool {
	if concurrency < 2 {
		concurrency = 2
	}
	if concurrency > 4 {
		concurrency = 4
	}
	return &WorkerPool{sem: make(chan struct{}, concurrency)}
}

// Submit tries to dispatch fn on a worker slot; returns false if saturated (caller may skip or fallback).
func (w *WorkerPool) Submit(ctx context.Context, fn func(context.Context)) bool {
	if w == nil {
		fn(ctx)
		return true
	}
	select {
	case w.sem <- struct{}{}:
		go func() {
			defer func() { <-w.sem }()
			fn(ctx)
		}()
		return true
	default:
		return false
	}
}
