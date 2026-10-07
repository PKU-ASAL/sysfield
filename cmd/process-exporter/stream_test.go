package main

import (
	"context"
	"flag"
	"github.com/stretchr/testify/require"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestExporterIgnoresStdinAndPollsArchive(t *testing.T) {
	if os.Getenv("CYBERFIELD_TEST_EXPORTER_CHILD") == "1" {
		flag.CommandLine = flag.NewFlagSet("exporter", flag.ExitOnError)
		os.Args = []string{"exporter", "-listen=127.0.0.1:0"}
		main()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestExporterIgnoresStdinAndPollsArchive$")
	command.Env = append(os.Environ(), "CYBERFIELD_TEST_EXPORTER_CHILD=1")
	command.Stdin = strings.NewReader("")
	output, err := command.CombinedOutput()
	require.Error(t, ctx.Err(), "archive polling must survive an empty stdin")
	require.Error(t, err)
	require.NotContains(t, string(output), "event stream ended")
}
