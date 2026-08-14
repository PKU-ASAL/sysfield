package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOnlyWorkerModesConstructWorkerDependencies(t *testing.T) {
	require.False(t, runsWorkers("api"))
	require.True(t, runsWorkers("worker"))
	require.True(t, runsWorkers("all"))
}
