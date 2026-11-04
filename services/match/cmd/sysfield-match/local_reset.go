package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"github.com/jackc/pgx/v5/pgxpool"
)

func readResetPassword(input io.Reader) (string, error) {
	raw, err := io.ReadAll(io.LimitReader(input, 1026))
	if err != nil {
		return "", err
	}
	if len(raw) > 1025 {
		return "", errors.New("password too long")
	}
	password := strings.TrimSuffix(string(raw), "\n")
	password = strings.TrimSuffix(password, "\r")
	if len(password) < 16 || len(password) > 1024 {
		return "", errors.New("password must be 16-1024 bytes")
	}
	return password, nil
}

func runLocalAdminReset() error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	if cfg.authMode != "local" {
		return errors.New("local-admin-reset requires local authentication mode")
	}
	info, err := os.Stdin.Stat()
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeCharDevice != 0 {
		return errors.New("pipe the new password to stdin; do not pass it as a CLI argument")
	}
	password, err := readResetPassword(os.Stdin)
	if err != nil {
		return err
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, cfg.databaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := postgres.NewLocalAdminStore(pool).ResetPassword(ctx, cfg.localAdminUsername, password); err != nil {
		return fmt.Errorf("reset local admin password: %w", err)
	}
	fmt.Println("local administrator password reset; existing sessions revoked")
	return nil
}
