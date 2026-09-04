package scripts_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// cyberfield-up.sh starts the control-plane and ingress services behind Compose
// profiles, and the operations guide has people start `observation` (tetragon)
// separately. `docker compose down` only considers services in the *active*
// profiles, and in this project every service is in a profile — postgres
// included (compose.yaml: profiles ["control-plane"]). A profile-less down
// therefore removes almost nothing and leaves the containers running while
// their database volume, runtime state and secrets are deleted out from under
// them. Observed 2026-09-02: `make clean` removed only postgres and both
// cyberfield-api and cyberfield-worker went unhealthy.
func TestCleanTearsDownEveryProfile(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "docker.log")
	installFakeDocker(t, dir, logPath)

	output, err := runClean(t, dir)
	require.NoError(t, err, string(output))

	invocations, err := os.ReadFile(logPath)
	require.NoError(t, err)

	down := ""
	for _, line := range strings.Split(string(invocations), "\n") {
		if strings.Contains(line, " down") {
			down = line
			break
		}
	}
	require.NotEmpty(t, down, "clean must invoke compose down; log:\n"+string(invocations))

	// Every profile declared in compose.yaml must be torn down, or those
	// containers survive the state wipe.
	for _, profile := range declaredComposeProfiles(t) {
		require.Contains(t, down, "--profile "+profile,
			"down must cover the %q profile or its containers survive the wipe", profile)
	}
	require.Contains(t, down, "--remove-orphans",
		"orphans (and any profile added later without updating this script) must be removed too")
}

// declaredComposeProfiles reads the profiles out of compose.yaml so a newly
// added profile fails this test instead of silently escaping cleanup.
func declaredComposeProfiles(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "deploy", "compose", "compose.yaml"))
	require.NoError(t, err)
	seen := map[string]bool{}
	var profiles []string
	for _, match := range regexp.MustCompile(`(?m)^\s*profiles:\s*\[([^\]]*)\]`).FindAllStringSubmatch(string(raw), -1) {
		for _, name := range strings.Split(match[1], ",") {
			name = strings.Trim(strings.TrimSpace(name), `"'`)
			if name != "" && !seen[name] {
				seen[name] = true
				profiles = append(profiles, name)
			}
		}
	}
	require.NotEmpty(t, profiles, "expected compose.yaml to declare profiles")
	return profiles
}

func runClean(t *testing.T, dir string) ([]byte, error) {
	t.Helper()
	// The script requires flock, which is absent on macOS. Skip rather than
	// fail so the suite stays usable on dev machines; CI runs ubuntu-latest.
	if _, err := exec.LookPath("flock"); err != nil {
		t.Skip("flock is unavailable; cyberfield-clean.sh cannot run here")
	}
	envFile := filepath.Join(dir, ".env")
	require.NoError(t, os.WriteFile(envFile, []byte(strings.Join([]string{
		"CYBERFIELD_COMPOSE_PROJECT=cyberfield-test",
		"CYBERFIELD_DEPLOYMENT_ID=deadbeef",
		"CYBERFIELD_HOME=" + filepath.Join(dir, "home"),
	}, "\n")+"\n"), 0o600))

	cmd := exec.Command("sh", "cyberfield-clean.sh")
	cmd.Env = append(os.Environ(),
		"PATH="+dir+":"+os.Getenv("PATH"),
		"CYBERFIELD_COMPOSE_ENV_FILE="+envFile,
	)
	return cmd.CombinedOutput()
}

// installFakeDocker records every docker invocation and answers the few queries
// the script makes, so the test never touches a real daemon.
func installFakeDocker(t *testing.T, dir, logPath string) {
	t.Helper()
	script := `#!/bin/sh
printf '%s\n' "$*" >>"` + logPath + `"
case "$1" in
  ps) exit 0 ;;              # no containers to verify ownership for
  inspect) exit 0 ;;
  run) exit 0 ;;             # the state-wiping helper container
  compose) exit 0 ;;
  *) exit 0 ;;
esac
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755))
	// flock is required by the script and is a real binary; leave it alone.
}
