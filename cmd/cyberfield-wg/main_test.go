package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestResolveForwardChain(t *testing.T) {
	orig := chainExists
	t.Cleanup(func() { chainExists = orig })

	t.Run("auto prefers docker-user", func(t *testing.T) {
		chainExists = func(c string) bool { return c == "DOCKER-USER" }
		got, err := resolveForwardChain(forwardAuto)
		require.NoError(t, err)
		require.Equal(t, "DOCKER-USER", got)
	})

	t.Run("auto degrades to forward", func(t *testing.T) {
		chainExists = func(string) bool { return false }
		got, err := resolveForwardChain(forwardAuto)
		require.NoError(t, err)
		require.Equal(t, "FORWARD", got)
	})

	t.Run("docker-user errors when absent", func(t *testing.T) {
		chainExists = func(string) bool { return false }
		_, err := resolveForwardChain(forwardDockerUser)
		require.Error(t, err)
	})

	t.Run("forward is forced", func(t *testing.T) {
		got, err := resolveForwardChain(forwardChain)
		require.NoError(t, err)
		require.Equal(t, "FORWARD", got)
	})

	t.Run("none returns empty", func(t *testing.T) {
		got, err := resolveForwardChain(forwardNone)
		require.NoError(t, err)
		require.Equal(t, "", got)
	})
}
