package main

import (
	"errors"
	"strings"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/serviceidentity"
)

// credential yields the bearer token the consumer presents upstream. It is
// read on every use so a rotated identity file is picked up without a restart.
type credential func() (string, error)

func identityFile(path string) credential {
	return func() (string, error) { return serviceidentity.Read(path) }
}

func linkToken(value string) credential {
	return func() (string, error) { return value, nil }
}

// upstreamCredentials chooses how this consumer authenticates.
//
// Beside the control plane it registers references with the observation
// service identity and pushes to Loki directly, without a credential. On a
// worker host it holds neither: it presents the worker's link token to the
// control plane's ingest for both.
func upstreamCredentials(link, identityPath string) (references, push credential, err error) {
	if link == "" {
		return identityFile(identityPath), nil, nil
	}
	if len(link) < 32 || strings.ContainsAny(link, " \t\r\n") {
		return nil, nil, errors.New("SYSFIELD_OBSERVATION_LINK_TOKEN must be at least 32 characters without whitespace")
	}
	return linkToken(link), linkToken(link), nil
}
