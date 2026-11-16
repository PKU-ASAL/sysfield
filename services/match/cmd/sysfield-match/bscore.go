package main

import (
	"context"
	"log"
	"time"
)

type bscoreWorker interface {
	Tick(context.Context, int) error
}

func runBScore(ctx context.Context, w bscoreWorker) {
	timer := time.NewTicker(3 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			step, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := w.Tick(step, 20)
			cancel()
			if err != nil && ctx.Err() == nil {
				log.Printf("B leaderboard refresh failed: %v", err)
			}
		}
	}
}
