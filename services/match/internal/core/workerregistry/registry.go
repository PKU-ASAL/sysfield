// Package workerregistry describes which execution hosts exist and in what state. It is the control plane's own
// record of "which workers are there"; what a worker actually runs is only ever reported by its own Sysbox.
// The package renders the four settings the adapters already parse, so the rules for what a valid worker is
// stay in one place each (the adapters), and a registry in the database and one in environment variables are
// the same thing to them.
package workerregistry

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

type State string

const (
	// Pending: registered but not yet usable. It receives no environments and is not read from.
	Pending State = "pending"
	// Active: receives new environments.
	Active State = "active"
	// Cordoned: keeps its environments, receives no new ones.
	Cordoned State = "cordoned"
	// Retired: terminal. Kept forever, because placement history, release evidence and audit point at it.
	Retired State = "retired"
)

var namePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,62}$`)

func ValidName(name string) bool { return namePattern.MatchString(name) }

func (s State) Valid() bool {
	return s == Pending || s == Active || s == Cordoned || s == Retired
}

// ModeVariable selects where the control plane gets its workers from. "database" means the registry table is the
// only source from the first start on, including an empty fleet that workers join later with `worker add`; unset
// keeps the earlier behaviour (environment variables until the table holds workers).
const ModeVariable = "SYSFIELD_WORKER_REGISTRY"

// DatabaseMode reports whether the registry is declared to live in the database.
func DatabaseMode(get func(string) string) bool {
	return strings.TrimSpace(get(ModeVariable)) == "database"
}

// CanTransition reports whether the state machine allows from -> to. Retirement is allowed only from cordoned, and
// only through the store's Retire, which also checks that nothing is left unreleased on the worker.
func CanTransition(from, to State) bool {
	switch {
	case from == Pending && to == Active:
		return true
	case from == Active && to == Cordoned, from == Cordoned && to == Active:
		return true
	case from == Cordoned && to == Retired:
		return true
	}
	return false
}

// Entry is one worker. Tokens are secrets: String never prints them and errors must not quote them.
type Entry struct {
	Name             string
	State            State
	Capacity         int
	RuntimeURL       string
	RuntimeToken     string
	GatewayID        string
	GatewayURL       string
	GatewayToken     string
	ObservationURL   string
	ObservationToken string
	InventoryURL     string
	// BlackboxURL is the worker's own service-probe address; empty means the worker has no SLA probe. Not a secret.
	BlackboxURL string
	Version     int
	Reason      string
}

func (e Entry) String() string { return fmt.Sprintf("worker %s (%s)", e.Name, e.State) }

func (e Entry) Validate() error {
	switch {
	case !ValidName(e.Name):
		return errors.New("worker name must be letters, digits, - and _ (at most 63 characters)")
	case !e.State.Valid():
		return errors.New("unknown worker state")
	case e.Capacity < 0:
		return errors.New("capacity must not be negative")
	case e.RuntimeURL == "" || e.RuntimeToken == "" || e.GatewayID == "" || e.GatewayURL == "" || e.GatewayToken == "" || e.InventoryURL == "":
		return errors.New("a worker needs sysbox, gateway and inventory endpoints and tokens")
	case (e.ObservationURL == "") != (e.ObservationToken == ""):
		return errors.New("observation url and token go together")
	case e.BlackboxURL != "" && !plainOrigin(e.BlackboxURL):
		return errors.New("the blackbox address must be a plain http(s) origin")
	}
	return nil
}

// Snapshot is the whole registry at one epoch. Every consumer builds its view from one snapshot, so the four
// settings always describe the same set of workers.
type Snapshot struct {
	Epoch   int64
	Entries []Entry
}

// serving are the workers a consumer must be able to reach or recognise: everything except pending ones.
func (s Snapshot) serving() []Entry {
	out := make([]Entry, 0, len(s.Entries))
	for _, e := range s.Entries {
		if e.State != Pending {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (s Snapshot) HasServing() bool { return len(s.serving()) > 0 }

func compact(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// RuntimeJSON renders SYSFIELD_SYSBOX_WORKERS_JSON. A cordoned or retired worker is rendered cordoned.
func (s Snapshot) RuntimeJSON() string {
	out := map[string]map[string]any{}
	for _, e := range s.serving() {
		item := map[string]any{"url": e.RuntimeURL, "token": e.RuntimeToken}
		if e.Capacity > 0 {
			item["capacity"] = e.Capacity
		}
		if e.State != Active {
			item["cordoned"] = true
		}
		if e.BlackboxURL != "" {
			item["blackbox"] = e.BlackboxURL
		}
		out[e.Name] = item
	}
	return compact(out)
}

// GatewaysJSON renders SYSFIELD_GATEWAYS_JSON.
func (s Snapshot) GatewaysJSON() string {
	out := map[string]map[string]string{}
	for _, e := range s.serving() {
		out[e.Name] = map[string]string{"id": e.GatewayID, "url": e.GatewayURL, "control_token": e.GatewayToken}
	}
	return compact(out)
}

// ObservationJSON renders SYSFIELD_OBSERVATION_WORKERS_JSON, or "" when no worker has an observation link.
func (s Snapshot) ObservationJSON() string {
	out := map[string]map[string]string{}
	for _, e := range s.serving() {
		if e.ObservationURL != "" {
			out[e.Name] = map[string]string{"url": e.ObservationURL, "token": e.ObservationToken}
		}
	}
	if len(out) == 0 {
		return ""
	}
	return compact(out)
}

// InventoryNamedJSON renders the same sources as InventoryJSON, keyed by worker name, so that the subnet allocator
// can tell which worker did not answer.
func (s Snapshot) InventoryNamedJSON() string {
	urls := map[string]string{}
	for _, e := range s.serving() {
		urls[e.Name] = e.InventoryURL
	}
	return compact(urls)
}

// InventoryJSON renders SYSFIELD_SUBNET_INVENTORY_URLS. Retired workers stay in: their networks may still exist.
func (s Snapshot) InventoryJSON() string {
	urls := []string{}
	for _, e := range s.serving() {
		urls = append(urls, e.InventoryURL)
	}
	return compact(urls)
}

// plainOrigin accepts scheme://host[:port] and nothing else: no path, query, fragment or credentials.
func plainOrigin(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil &&
		u.Path == "" && u.RawQuery == "" && u.Fragment == "" && !u.ForceQuery && u.Opaque == ""
}
