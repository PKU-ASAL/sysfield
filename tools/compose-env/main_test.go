package main

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestEnvironmentParsesFirstEqualsOnly(t *testing.T) {
	got := environment([]string{"TOKEN=a=b=c", "EMPTY="})
	require.Equal(t, "a=b=c", got["TOKEN"])
	require.Equal(t, "", got["EMPTY"])
}

func TestCommandFlagsExtractValues(t *testing.T) {
	got := commandFlags([]string{"-interface", "wg-cyberfield", "-listen-port", "51820"})
	require.Equal(t, "wg-cyberfield", got["interface"])
	require.Equal(t, "51820", got["listen-port"])
}

func TestHostHealthURLReplacesDockerHostWithGateway(t *testing.T) {
	parsed, err := url.Parse("http://host.docker.internal:9877")
	require.NoError(t, err)
	require.Equal(t, "http://172.17.0.1:9877", hostHealthURL(parsed, "172.17.0.1"))
}

func TestSafeValueRejectsNewlinesAndWhitespace(t *testing.T) {
	require.True(t, safeValue("base64+/="))
	require.False(t, safeValue("contains space"))
	require.False(t, safeValue("line\nbreak"))
	require.False(t, safeValue("$(command)"))
	require.False(t, safeValue("value#comment"))
}

func TestDatabasePasswordMustBeURLUnreserved(t *testing.T) {
	require.True(t, safeDatabasePassword("hex-or_url.safe~password"))
	require.False(t, safeDatabasePassword("breaks@host"))
	require.False(t, safeDatabasePassword("breaks/path"))
}

func TestMountVolumeNameReturnsNamedVolumeIdentity(t *testing.T) {
	var value container
	value.Mounts = append(value.Mounts, mount{Type: "volume", Name: "custom-runtime", Source: "/var/lib/docker/volumes/custom-runtime/_data", Destination: "/run/cyberfield"})
	require.Equal(t, "custom-runtime", mountVolumeName(value, "/run/cyberfield"))
}
