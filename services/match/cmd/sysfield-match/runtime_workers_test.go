package main

import (
	"strings"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/sysbox"
	"github.com/stretchr/testify/require"
)

func TestWithoutARegistryTheConfiguredSysboxIsTheOnlyWorker(t *testing.T) {
	workers, err := runtimeWorkers("", "http://sysbox-api:9876", "local-token")
	require.NoError(t, err)
	require.Equal(t, []sysbox.Worker{{Name: sysbox.LocalWorker, URL: "http://sysbox-api:9876", Token: "local-token"}}, workers)
}

func TestARegistryReplacesTheSingleSysboxSetting(t *testing.T) {
	workers, err := runtimeWorkers(`{"worker-a":{"url":"http://10.0.0.2:39876","token":"a-token"},"worker-b":{"url":"http://10.0.0.3:39876","token":"b-token"}}`,
		"http://sysbox-api:9876", "local-token")
	require.NoError(t, err)
	require.Len(t, workers, 2)
	require.Equal(t, "worker-a", workers[0].Name)
	require.Equal(t, "http://10.0.0.3:39876", workers[1].URL)
}

func TestAnInvalidRegistryStopsStartupWithoutEchoingIt(t *testing.T) {
	token := strings.Repeat("t0ken", 8)
	_, err := runtimeWorkers(`{"worker-a":{"url":"http://10.0.0.2:39876","token":"`+token+`","extra":1}}`, "http://sysbox-api:9876", "local-token")
	require.ErrorContains(t, err, "SYSFIELD_SYSBOX_WORKERS_JSON")
	require.NotContains(t, err.Error(), token)
}
