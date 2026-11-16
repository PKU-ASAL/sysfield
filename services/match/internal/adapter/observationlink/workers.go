package observationlink

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strings"
)

// Worker is one worker host's end of the observation link, as configured on
// the control plane. The token is shared with that worker only and is used in
// both directions: to read its archive and to accept what its consumer sends.
type Worker struct {
	Name  string
	URL   string
	Token string
}

// ParseWorkers reads the control-plane setting {name: {"url", "token"}}.
// An empty value means every archive is local. Errors never quote the input.
func ParseWorkers(raw string) ([]Worker, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var entries map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &entries) != nil {
		return nil, errors.New("observation workers: not a JSON object")
	}
	workers := make([]Worker, 0, len(entries))
	urls, tokens := map[string]bool{}, map[string]bool{}
	for name, body := range entries {
		var entry struct {
			URL   string `json:"url"`
			Token string `json:"token"`
		}
		decoder := json.NewDecoder(bytes.NewReader(body))
		decoder.DisallowUnknownFields()
		if strings.TrimSpace(name) == "" || decoder.Decode(&entry) != nil {
			return nil, errors.New("observation workers: each entry needs a name, url and token")
		}
		parsed, err := url.Parse(strings.TrimRight(entry.URL, "/"))
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil ||
			parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Path != "" {
			return nil, errors.New("observation workers: url must be a plain http(s) origin")
		}
		if validateToken(entry.Token) != nil {
			return nil, errors.New("observation workers: token must be at least 32 characters without whitespace")
		}
		if urls[parsed.String()] || tokens[entry.Token] {
			return nil, errors.New("observation workers: each worker needs its own url and token")
		}
		urls[parsed.String()], tokens[entry.Token] = true, true
		workers = append(workers, Worker{Name: name, URL: parsed.String(), Token: entry.Token})
	}
	sort.Slice(workers, func(i, j int) bool { return workers[i].Name < workers[j].Name })
	return workers, nil
}

// Identify returns a function mapping an Authorization header to the worker
// whose token it carries. Every configured token is compared in constant time.
func Identify(workers []Worker) func(header string) (string, bool) {
	return func(header string) (string, bool) {
		const prefix = "Bearer "
		if !strings.HasPrefix(header, prefix) {
			return "", false
		}
		presented, name := []byte(header[len(prefix):]), ""
		for _, worker := range workers {
			if subtle.ConstantTimeCompare(presented, []byte(worker.Token)) == 1 {
				name = worker.Name
			}
		}
		return name, name != ""
	}
}
