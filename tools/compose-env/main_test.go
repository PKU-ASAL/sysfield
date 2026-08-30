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
