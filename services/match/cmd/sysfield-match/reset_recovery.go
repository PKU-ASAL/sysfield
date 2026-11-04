package main

import (
	"context"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reset"
	"log"
	"time"
)

func runResetRecovery(ctx context.Context, u *reset.UseCase, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		step, cancel := context.WithTimeout(ctx, 30*time.Second)
		if err := u.RecoverRequests(step); err != nil && ctx.Err() == nil {
			log.Printf("reset recovery: %v", err)
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
