package main

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The recovery capability lives in a goroutine started from run(), and the use
// case has to be given the gate that serializes grants and revokes. Nothing else
// in the suite reads run(), so dropping either line would withdraw F04's fix
// with every test still green.
func TestMainStartsTheAccessRecoveryWorker(t *testing.T) {
	source, err := os.ReadFile("main.go")
	require.NoError(t, err)

	require.True(t, strings.Contains(string(source), "wireResourceExecution("),
		"the access use case must share the gate every grant and revoke takes")
	require.True(t, strings.Contains(string(source), "go runAccessRecovery("),
		"run() must start the recovery worker")
}

// localEnvConfig sets the minimum a local-mode deployment must provide, so each
// case below only has to state the variable it is actually testing.
func localEnvConfig(t *testing.T) {
	t.Helper()
	t.Setenv("CYBERFIELD_AUTH_MODE", "local")
	t.Setenv("LOCAL_ADMIN_USERNAME", "admin")
	t.Setenv("CYBERFIELD_AUTH_ORIGIN", "https://field.example.test")
	t.Setenv("OAUTH_CLIENT_ID", "")
}

// TestAccessRecoveryIntervalIsConfigurable pins the tick recovery runs on. The
// default must stay slower than the convergence loop: a round replays every
// live peer, so running it at the loop's cadence would multiply data-plane
// traffic for no benefit.
func TestAccessRecoveryIntervalIsConfigurable(t *testing.T) {
	localEnvConfig(t)
	t.Setenv("CYBERFIELD_ACCESS_RECOVERY_INTERVAL", "")
	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("default recovery interval: %v", err)
	}
	if cfg.accessRecoveryInterval != 30*time.Second {
		t.Fatalf("default recovery interval = %s, want 30s", cfg.accessRecoveryInterval)
	}
	if cfg.accessRecoveryInterval <= cfg.reconcileInterval {
		t.Fatalf("recovery interval %s must be slower than the loop's %s", cfg.accessRecoveryInterval, cfg.reconcileInterval)
	}

	t.Setenv("CYBERFIELD_ACCESS_RECOVERY_INTERVAL", "2m")
	if cfg, err = loadConfig(); err != nil || cfg.accessRecoveryInterval != 2*time.Minute {
		t.Fatalf("configured recovery interval: %s %v", cfg.accessRecoveryInterval, err)
	}
}

// A zero tick would panic at startup, a sub-second one would turn a full peer
// replay into a busy loop against the gate every operation takes, and a
// malformed value must not fall back silently.
func TestAccessRecoveryIntervalRejectsUnusableValues(t *testing.T) {
	localEnvConfig(t)
	for _, value := range []string{"not-a-duration", "0s", "-30s", "1ms", "999ms"} {
		t.Setenv("CYBERFIELD_ACCESS_RECOVERY_INTERVAL", value)
		if _, err := loadConfig(); err == nil {
			t.Fatalf("accepted unusable recovery interval %q", value)
		}
	}
	t.Setenv("CYBERFIELD_ACCESS_RECOVERY_INTERVAL", "1s")
	if cfg, err := loadConfig(); err != nil || cfg.accessRecoveryInterval != time.Second {
		t.Fatalf("floor of 1s must be accepted: %s %v", cfg.accessRecoveryInterval, err)
	}
}
