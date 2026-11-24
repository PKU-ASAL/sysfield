package sysbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/access"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/resourceusage"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/slatargets"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/placement"
)

// LocalWorker names the single execution host of an installation that
// configures no worker registry.
const LocalWorker = "local"

var (
	// ErrTopologyNotPlaced means no worker is on record for the topology and
	// there is more than one it could be on. The fleet never guesses.
	ErrTopologyNotPlaced = errors.New("sysbox: topology has no recorded worker")
	// ErrWorkerNotRegistered means the topology was placed on a worker the
	// registry no longer lists. Its resources may still exist there.
	ErrWorkerNotRegistered = errors.New("sysbox: recorded worker is not registered")

	workerName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
)

// runtime is one execution host's Sysbox, as far as the control plane uses it.
type runtime interface {
	SubmitApply(context.Context, reconcile.ApplyRequest) (reconcile.OperationReceipt, error)
	ObserveApply(context.Context, string, string, string) (reconcile.OperationObservation, error)
	SubmitDestroy(context.Context, reconcile.DestroyRequest) (reconcile.OperationReceipt, error)
	ObserveOperation(context.Context, string, string, string) (reconcile.OperationObservation, error)
	InspectResources(context.Context, string) ([]reconcile.RuntimeResource, error)
	DeleteMetadata(context.Context, string) error
	Observe(context.Context, string) (*campaign.TopologyStatus, error)
	Resources(context.Context, string) ([]resourceusage.Resource, error)
	ObserveReleaseAbsence(context.Context, string) (bool, error)
	ListManaged(context.Context, string) ([]string, error)
	Publish(context.Context, map[string][]byte) (string, error)
	CheckRuntimeCapabilities(context.Context) error
}

// Worker is one execution host: a complete Sysbox of its own that shares
// nothing with the others.
type Worker struct {
	Name  string
	URL   string
	Token string
	// Capacity is the largest number of live environments placed here; zero
	// leaves admission to the worker's Sysbox.
	Capacity int
	// Cordoned keeps the worker's environments and places no new ones on it.
	Cordoned bool
	// Blackbox is the origin of this worker's own service probe (the SLA page's external probe); empty means the
	// worker has none. The environment networks are reachable only from the worker's host, so the probe has to run there.
	Blackbox string

	runtime runtime
}

// ParseWorkers reads the registry {name: {"url","token","capacity","cordoned"}}.
// An empty value means a single local execution host. Errors never quote the
// input, which carries tokens.
func ParseWorkers(raw string) ([]Worker, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var entries map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &entries) != nil || len(entries) == 0 {
		return nil, errors.New("sysbox workers: expected a non-empty JSON object")
	}
	workers, urls := make([]Worker, 0, len(entries)), map[string]bool{}
	for name, body := range entries {
		var entry struct {
			URL      string `json:"url"`
			Token    string `json:"token"`
			Capacity int    `json:"capacity"`
			Cordoned bool   `json:"cordoned"`
			Blackbox string `json:"blackbox"`
		}
		decoder := json.NewDecoder(bytes.NewReader(body))
		decoder.DisallowUnknownFields()
		if !workerName.MatchString(name) || decoder.Decode(&entry) != nil {
			return nil, errors.New("sysbox workers: each entry needs a valid name, url and token")
		}
		parsed, err := url.Parse(strings.TrimRight(entry.URL, "/"))
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil ||
			parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Path != "" {
			return nil, errors.New("sysbox workers: url must be a plain http(s) origin")
		}
		if entry.Token == "" || strings.ContainsAny(entry.Token, " \t\r\n") {
			return nil, errors.New("sysbox workers: token must be non-empty without whitespace")
		}
		if entry.Capacity < 0 {
			return nil, errors.New("sysbox workers: capacity must not be negative")
		}
		if urls[parsed.String()] {
			return nil, errors.New("sysbox workers: each worker needs its own url")
		}
		urls[parsed.String()] = true
		blackbox, err := parseBlackbox(entry.Blackbox)
		if err != nil {
			return nil, err
		}
		workers = append(workers, Worker{Name: name, URL: parsed.String(), Token: entry.Token, Capacity: entry.Capacity, Cordoned: entry.Cordoned, Blackbox: blackbox})
	}
	sort.Slice(workers, func(i, j int) bool { return workers[i].Name < workers[j].Name })
	return workers, nil
}

// roomReader is implemented by a runtime that can state its remaining capacity; the others are unknown to placement.
type roomReader interface {
	Capacity(ctx context.Context, agent string) (placement.Room, error)
}

// Placements reads the worker recorded for a topology.
type Placements interface {
	Placement(ctx context.Context, topology string) (worker string, placedAt time.Time, placed bool, err error)
}

// Fleet presents every worker's Sysbox as one runtime. An operation on a
// topology goes to the worker recorded for it and to no other; the fleet
// neither chooses workers nor moves topologies.
type Fleet struct {
	// registry guards workers and byName, which Replace swaps while operations are in flight. An operation
	// that already holds a worker's client finishes on it; only lookups made afterwards see the new set.
	registry   sync.RWMutex
	workers    []Worker // ordered by name
	byName     map[string]runtime
	placements Placements

	probeTimeout, probeTTL time.Duration
	mu                     sync.Mutex
	probedAt               time.Time
	probed                 []placement.Worker
}

// NewFleet connects to each registered worker's Sysbox. Only the capability
// check works until WithPlacements supplies the record that routes topologies,
// so startup can refuse an incompatible Sysbox before it touches the database.
func NewFleet(workers []Worker) (*Fleet, error) {
	connected := make([]Worker, 0, len(workers))
	for _, worker := range workers {
		client, err := NewClientWithToken(worker.URL, worker.Token)
		if err != nil {
			return nil, fmt.Errorf("sysbox worker %s: %w", worker.Name, err)
		}
		worker.runtime = client
		connected = append(connected, worker)
	}
	return newFleet(connected)
}

// NewEmptyFleet is a fleet with no worker yet: every lookup fails as "not placed" and placement finds no eligible
// worker, until Replace gives it the first one. Only a control plane started in database registry mode has one.
func NewEmptyFleet() *Fleet {
	return &Fleet{byName: map[string]runtime{}, probeTimeout: 3 * time.Second, probeTTL: 5 * time.Second}
}

// WithPlacements sets the record of which worker holds each topology.
func (f *Fleet) WithPlacements(placements Placements) *Fleet {
	f.placements = placements
	return f
}

func newFleet(workers []Worker) (*Fleet, error) {
	if len(workers) == 0 {
		return nil, errors.New("sysbox fleet: at least one worker is required")
	}
	fleet := &Fleet{byName: map[string]runtime{}, probeTimeout: 3 * time.Second, probeTTL: 5 * time.Second}
	for _, worker := range workers {
		if !workerName.MatchString(worker.Name) || worker.runtime == nil || fleet.byName[worker.Name] != nil {
			return nil, errors.New("sysbox fleet: worker names must be valid and unique")
		}
		fleet.byName[worker.Name] = worker.runtime
		fleet.workers = append(fleet.workers, worker)
	}
	sort.Slice(fleet.workers, func(i, j int) bool { return fleet.workers[i].Name < fleet.workers[j].Name })
	return fleet, nil
}

// route returns the Sysbox holding the topology. With a single worker an
// unrecorded topology can only be there, which is how an installation that
// predates placement records keeps working.
func (f *Fleet) route(ctx context.Context, topology string) (runtime, error) {
	worker, _, placed, err := f.placement(ctx, topology)
	if err != nil {
		return nil, fmt.Errorf("sysbox: read placement of %s: %w", topology, err)
	}
	workers, byName := f.members()
	if !placed {
		if len(workers) == 1 {
			return workers[0].runtime, nil
		}
		return nil, fmt.Errorf("%w: %s", ErrTopologyNotPlaced, topology)
	}
	host, ok := byName[worker]
	if !ok {
		return nil, fmt.Errorf("%w: %s on %s", ErrWorkerNotRegistered, topology, worker)
	}
	return host, nil
}

func (f *Fleet) placement(ctx context.Context, topology string) (string, time.Time, bool, error) {
	if f.placements == nil {
		return "", time.Time{}, false, errors.New("placement record not configured")
	}
	return f.placements.Placement(ctx, topology)
}

func (f *Fleet) SubmitApply(ctx context.Context, r reconcile.ApplyRequest) (reconcile.OperationReceipt, error) {
	host, err := f.route(ctx, r.Topology)
	if err != nil {
		return reconcile.OperationReceipt{}, err
	}
	return host.SubmitApply(ctx, r)
}

func (f *Fleet) ObserveApply(ctx context.Context, ref, topology, key string) (reconcile.OperationObservation, error) {
	host, err := f.route(ctx, topology)
	if err != nil {
		return reconcile.OperationObservation{}, err
	}
	return host.ObserveApply(ctx, ref, topology, key)
}

func (f *Fleet) SubmitDestroy(ctx context.Context, r reconcile.DestroyRequest) (reconcile.OperationReceipt, error) {
	host, err := f.route(ctx, r.Topology)
	if err != nil {
		return reconcile.OperationReceipt{}, err
	}
	return host.SubmitDestroy(ctx, r)
}

func (f *Fleet) ObserveOperation(ctx context.Context, ref, topology, key string) (reconcile.OperationObservation, error) {
	host, err := f.route(ctx, topology)
	if err != nil {
		return reconcile.OperationObservation{}, err
	}
	return host.ObserveOperation(ctx, ref, topology, key)
}

func (f *Fleet) InspectResources(ctx context.Context, topology string) ([]reconcile.RuntimeResource, error) {
	host, err := f.route(ctx, topology)
	if err != nil {
		return nil, err
	}
	return host.InspectResources(ctx, topology)
}

func (f *Fleet) DeleteMetadata(ctx context.Context, topology string) error {
	host, err := f.route(ctx, topology)
	if err != nil {
		return err
	}
	return host.DeleteMetadata(ctx, topology)
}

// Observe reports a topology that was never sent to any worker as missing,
// exactly as a single Sysbox reports a topology it has never seen.
func (f *Fleet) Observe(ctx context.Context, topology string) (*campaign.TopologyStatus, error) {
	host, err := f.route(ctx, topology)
	if errors.Is(err, ErrTopologyNotPlaced) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return host.Observe(ctx, topology)
}

func (f *Fleet) Resources(ctx context.Context, topology string) ([]resourceusage.Resource, error) {
	host, err := f.route(ctx, topology)
	if err != nil {
		return nil, err
	}
	return host.Resources(ctx, topology)
}

// ObserveReleaseAbsence asks the recorded worker. Without a record the
// topology is absent only if every worker's catalog says so: one unreachable
// worker leaves the question open.
func (f *Fleet) ObserveReleaseAbsence(ctx context.Context, topology string) (bool, error) {
	host, err := f.route(ctx, topology)
	if err == nil {
		return host.ObserveReleaseAbsence(ctx, topology)
	}
	if !errors.Is(err, ErrTopologyNotPlaced) {
		return false, err
	}
	workers, _ := f.members()
	for _, worker := range workers {
		absent, err := worker.runtime.ObserveReleaseAbsence(ctx, topology)
		if err != nil {
			return false, fmt.Errorf("sysbox worker %s: %w", worker.Name, err)
		}
		if !absent {
			return false, nil
		}
	}
	return true, nil
}

// ListManaged is the union over all workers; it is incomplete, and therefore
// an error, if any worker cannot be asked.
func (f *Fleet) ListManaged(ctx context.Context, prefix string) ([]string, error) {
	seen := map[string]bool{}
	workers, _ := f.members()
	for _, worker := range workers {
		names, err := worker.runtime.ListManaged(ctx, prefix)
		if err != nil {
			return nil, fmt.Errorf("sysbox worker %s: %w", worker.Name, err)
		}
		for _, name := range names {
			seen[name] = true
		}
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

// SLATargets asks every worker, in parallel and independently, for its topologies and their node addresses. A
// worker that cannot be asked is reported with an error and nothing else; the others are unaffected.
func (f *Fleet) SLATargets(ctx context.Context, prefix string) []slatargets.Worker {
	workers, _ := f.members()
	out := make([]slatargets.Worker, len(workers))
	var wg sync.WaitGroup
	for i, worker := range workers {
		wg.Add(1)
		go func(i int, name string, host runtime, probeOrigin string) {
			defer wg.Done()
			result := slatargets.Worker{Worker: name, Topologies: []slatargets.Topology{}}
			switch probe := probeHost(probeOrigin); {
			case probe != "":
				result.ProbeHost = probe
			case name != LocalWorker:
				result.Unprobed = true
			}
			names, err := host.ListManaged(ctx, prefix)
			if err != nil {
				result.Error = "list topologies: " + err.Error()
				out[i] = result
				return
			}
			for _, topology := range names {
				status, err := host.Observe(ctx, topology)
				if err != nil {
					// Keep what was read; say the answer is partial.
					result.Error = "observe " + topology + ": " + err.Error()
					continue
				}
				if status == nil {
					continue
				}
				nodes := map[string]string{}
				for _, node := range status.Nodes {
					if node.Address != "" {
						nodes[node.Name] = node.Address
					}
				}
				result.Topologies = append(result.Topologies, slatargets.Topology{Name: topology, Nodes: nodes})
			}
			out[i] = result
		}(i, worker.Name, worker.runtime, worker.Blackbox)
	}
	wg.Wait()
	return out
}

// Publish uploads the revision to every worker, since any of them may be
// asked to apply it. Revisions are content-addressed, so all must agree.
func (f *Fleet) Publish(ctx context.Context, files map[string][]byte) (string, error) {
	revision := ""
	workers, _ := f.members()
	for _, worker := range workers {
		got, err := worker.runtime.Publish(ctx, files)
		if err != nil {
			return "", fmt.Errorf("sysbox worker %s: %w", worker.Name, err)
		}
		if revision != "" && got != revision {
			return "", fmt.Errorf("sysbox worker %s returned a different revision for the same files", worker.Name)
		}
		revision = got
	}
	return revision, nil
}

// CheckRuntimeCapabilities requires every registered worker to support the
// runtime contract.
func (f *Fleet) CheckRuntimeCapabilities(ctx context.Context) error {
	workers, _ := f.members()
	for _, worker := range workers {
		if err := worker.runtime.CheckRuntimeCapabilities(ctx); err != nil {
			return fmt.Errorf("sysbox worker %s: %w", worker.Name, err)
		}
	}
	return nil
}

// GetPlacement answers which worker's gateway serves a topology from the
// control plane's own record.
func (f *Fleet) GetPlacement(ctx context.Context, topology string) (access.TopologyPlacement, error) {
	worker, placedAt, placed, err := f.placement(ctx, topology)
	if err != nil {
		return access.TopologyPlacement{}, fmt.Errorf("sysbox: read placement of %s: %w", topology, err)
	}
	if !placed {
		return access.TopologyPlacement{}, fmt.Errorf("%w: %s", ErrTopologyNotPlaced, topology)
	}
	return access.TopologyPlacement{Topology: topology, Worker: worker, Protocol: placementProtocol, BoundAt: placedAt}, nil
}

// Workers lists the registry with each worker's current availability, for the
// placement decision. Probes run concurrently with a short deadline and are
// shared by a burst of placements.
func (f *Fleet) Workers(ctx context.Context) []placement.Worker {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.probed != nil && time.Since(f.probedAt) < f.probeTTL {
		return append([]placement.Worker(nil), f.probed...)
	}
	probeCtx, cancel := context.WithTimeout(ctx, f.probeTimeout)
	defer cancel()
	members, _ := f.members()
	result := make([]placement.Worker, len(members))
	var wg sync.WaitGroup
	for i, worker := range members {
		result[i] = placement.Worker{Name: worker.Name, Capacity: worker.Capacity, Cordoned: worker.Cordoned}
		wg.Add(1)
		go func(i int, name string, host runtime) {
			defer wg.Done()
			result[i].Available = host.CheckRuntimeCapabilities(probeCtx) == nil
			// The room is read only from a runtime that answers, under the worker's own name (a worker's agent is
			// named like the worker). Any failure leaves it unknown; it never makes the worker unavailable.
			if reader, ok := host.(roomReader); ok && result[i].Available {
				if room, err := reader.Capacity(probeCtx, name); err == nil {
					result[i].Room = &room
				}
			}
		}(i, worker.Name, worker.runtime)
	}
	wg.Wait()
	f.probed, f.probedAt = result, time.Now()
	return append([]placement.Worker(nil), result...)
}

// members returns the current workers (ordered by name) and the lookup by name. The slice and map belong to
// one generation of the registry and are never modified after Replace publishes them.
func (f *Fleet) members() ([]Worker, map[string]runtime) {
	f.registry.RLock()
	defer f.registry.RUnlock()
	return f.workers, f.byName
}

// Replace swaps the registered workers for a new set without disturbing operations in flight. A worker whose
// url and token are unchanged keeps its client. The new set must be valid as a whole (the same rules as at
// startup); on error nothing changes. It does not probe: callers that add a worker check it first.
func (f *Fleet) Replace(workers []Worker) error {
	if len(workers) == 0 {
		return errors.New("sysbox fleet: at least one worker is required")
	}
	old, _ := f.members()
	reuse := map[string]Worker{}
	for _, w := range old {
		reuse[w.Name] = w
	}
	next := make([]Worker, 0, len(workers))
	for _, w := range workers {
		if prev, ok := reuse[w.Name]; ok && prev.URL == w.URL && prev.Token == w.Token && prev.runtime != nil {
			w.runtime = prev.runtime
		} else {
			client, err := NewClientWithToken(w.URL, w.Token)
			if err != nil {
				return fmt.Errorf("sysbox worker %s: %w", w.Name, err)
			}
			w.runtime = client
		}
		next = append(next, w)
	}
	fresh, err := newFleet(next)
	if err != nil {
		return err
	}
	f.registry.Lock()
	f.workers, f.byName = fresh.workers, fresh.byName
	f.registry.Unlock()
	f.mu.Lock()
	f.probed = nil // the next placement probes the new set
	f.mu.Unlock()
	return nil
}

// Names lists the registered workers, ordered by name.
func (f *Fleet) Names() []string {
	workers, _ := f.members()
	names := make([]string, 0, len(workers))
	for _, w := range workers {
		names = append(names, w.Name)
	}
	return names
}

// Probe checks one candidate worker's runtime capabilities without registering it.
func Probe(ctx context.Context, w Worker) error {
	client, err := NewClientWithToken(w.URL, w.Token)
	if err != nil {
		return err
	}
	return client.CheckRuntimeCapabilities(ctx)
}

// parseBlackbox accepts "" (no probe) or a plain http(s) origin.
func parseBlackbox(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(strings.TrimRight(raw, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("sysbox workers: blackbox must be a plain http(s) origin")
	}
	return u.String(), nil
}

// probeHost turns a probe origin into the host:port Prometheus scrapes ("" for none).
func probeHost(origin string) string {
	if origin == "" {
		return ""
	}
	u, err := url.Parse(origin)
	if err != nil {
		return ""
	}
	return u.Host
}
