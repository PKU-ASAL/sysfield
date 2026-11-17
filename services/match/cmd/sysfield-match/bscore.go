package main

import (
	"context"
	bs "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/adjustedscoring"
	"log"
)

type bscoreWorker interface {
	Tick(context.Context, int) error
}

func runBScore(ctx context.Context, w bscoreWorker) {
	bs.Run(ctx, w, func(err error) { log.Printf("B leaderboard refresh failed: %v", err) })
}
