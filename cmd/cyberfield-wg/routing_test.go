package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIsolationRules(t *testing.T) {
	require.Equal(t, [][]string{
		{"-s", "10.204.0.0/14", "-j", "DROP"},
		{"-i", "cfwg0", "-s", "100.64.0.0/24", "-d", "10.204.0.0/14", "-j", "DROP"},
		{"-i", "cfwg0", "-s", "100.64.0.0/24", "-d", "172.16.0.0/12", "-j", "DROP"},
	}, inputIsolationRules())
	require.Equal(t, [][]string{
		{"-s", "10.204.0.0/14", "-d", "172.16.0.0/12", "-j", "DROP"},
		{"-i", "cfwg0", "-s", "100.64.0.0/24", "-d", "172.16.0.0/12", "-j", "DROP"},
	}, forwardIsolationRules())
	require.Equal(t, [][]string{
		{"-s", "172.30.252.0/24", "-p", "tcp", "-m", "multiport", "--dports", "3100,39090,9115,39876,39881", "-j", "DROP"},
	}, dshInputIsolationRules())
	require.Equal(t, [][]string{
		{"-s", "172.30.252.0/24", "-d", "172.16.0.0/12", "-j", "DROP"},
	}, dshForwardIsolationRules())
}
