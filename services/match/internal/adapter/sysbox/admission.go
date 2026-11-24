package sysbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/placement"
)

// ErrAdmissionUnknown means the runtime did not answer whether it would admit an environment: it predates the check,
// has no fresh inventory, or could not be reached. It is not a refusal. Placement keeps such a worker as a candidate
// and leaves the decision to the runtime's own admission, as it always did.
var ErrAdmissionUnknown = errors.New("sysbox: the runtime does not say whether it would admit this environment")

// AdmissionCheck asks POST /v1/topologies/{name}/admission-check whether the runtime would admit an Apply of the
// revision with these inputs now. It reserves nothing. The inputs are the ones the Apply will carry (they hold the
// environment's flags): they go to the same runtime, over the same credentialed channel, and are never logged.
func (c *Client) AdmissionCheck(ctx context.Context, topology, revision string, inputs map[string]string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	body := struct {
		Revision string            `json:"revision"`
		Inputs   map[string]string `json:"inputs,omitempty"`
	}{revision, inputs}
	req, err := c.jsonRequest(ctx, http.MethodPost, &url.URL{Path: "/v1/topologies/" + url.PathEscape(topology) + "/admission-check"}, body)
	if err != nil {
		return false, ErrAdmissionUnknown
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return false, fmt.Errorf("%w: %v", ErrAdmissionUnknown, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("%w: HTTP %d", ErrAdmissionUnknown, resp.StatusCode)
	}
	var answer struct {
		Decision string `json:"decision"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&answer) != nil {
		return false, fmt.Errorf("%w: invalid answer", ErrAdmissionUnknown)
	}
	switch answer.Decision {
	case "fits":
		return true, nil
	case "insufficient":
		return false, nil
	}
	return false, fmt.Errorf("%w: unexpected decision", ErrAdmissionUnknown)
}

// admitter is implemented by a runtime that can answer an admission check; the others are unknown to placement.
type admitter interface {
	AdmissionCheck(ctx context.Context, topology, revision string, inputs map[string]string) (bool, error)
}

// Admit asks one worker's runtime whether it would admit this environment, as a placement.Fit. Anything but a clear
// yes or no (an unregistered worker, an older runtime, a failed question) is FitUnknown.
func (f *Fleet) Admit(ctx context.Context, worker, topology, revision string, inputs map[string]string) placement.Fit {
	_, byName := f.members()
	host, ok := byName[worker]
	if !ok {
		return placement.FitUnknown
	}
	asker, ok := host.(admitter)
	if !ok {
		return placement.FitUnknown
	}
	fits, err := asker.AdmissionCheck(ctx, topology, revision, inputs)
	switch {
	case err != nil:
		return placement.FitUnknown
	case fits:
		return placement.FitYes
	}
	return placement.FitNo
}
