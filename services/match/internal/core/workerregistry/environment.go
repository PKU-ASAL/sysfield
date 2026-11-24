package workerregistry

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"sort"
	"strings"
)

// FromEnvironment turns the four environment settings into registry entries so an installation can move its
// registry into the database. It adopts only what it can reproduce exactly: the entries are rendered back and
// must mean the same as the input, otherwise nothing is imported. Errors never quote the input (it has tokens).
//
// The subnet inventory list has no worker names, so each worker's inventory is the one listed on the same host as
// its sysbox url; a host with zero or several candidates is refused rather than guessed.
func FromEnvironment(runtimeRaw, gateways, observation, inventory string) ([]Entry, error) {
	if strings.TrimSpace(runtimeRaw) == "" {
		return nil, errors.New("SYSFIELD_SYSBOX_WORKERS_JSON is empty: there is nothing to import")
	}
	var runtimes map[string]struct {
		URL      string `json:"url"`
		Token    string `json:"token"`
		Capacity int    `json:"capacity"`
		Cordoned bool   `json:"cordoned"`
	}
	var gw map[string]struct {
		ID           string `json:"id"`
		URL          string `json:"url"`
		ControlToken string `json:"control_token"`
	}
	var obs map[string]struct {
		URL   string `json:"url"`
		Token string `json:"token"`
	}
	var inv []string
	for _, item := range []struct {
		raw string
		dst any
		def string
	}{{runtimeRaw, &runtimes, ""}, {gateways, &gw, "{}"}, {observation, &obs, "{}"}, {inventory, &inv, "[]"}} {
		raw := item.raw
		if strings.TrimSpace(raw) == "" {
			raw = item.def
		}
		if raw == "" || json.Unmarshal([]byte(raw), item.dst) != nil {
			return nil, errors.New("a worker setting is not valid JSON of the expected shape")
		}
	}
	for name := range gw {
		if _, ok := runtimes[name]; !ok {
			return nil, errors.New("a gateway entry has no matching worker: the keys must be the same worker names")
		}
	}
	for name := range obs {
		if _, ok := runtimes[name]; !ok {
			return nil, errors.New("an observation entry has no matching worker: the keys must be the same worker names")
		}
	}
	byHost := map[string][]string{}
	for _, u := range inv {
		byHost[hostOf(u)] = append(byHost[hostOf(u)], u)
	}
	names := make([]string, 0, len(runtimes))
	for name := range runtimes {
		names = append(names, name)
	}
	sort.Strings(names)
	entries := make([]Entry, 0, len(names))
	used := map[string]bool{}
	for _, name := range names {
		g, ok := gw[name]
		if !ok {
			return nil, fmt.Errorf("worker %s has no gateway entry; every field is needed to reproduce the registry exactly", name)
		}
		urls := byHost[hostOf(runtimes[name].URL)]
		if len(urls) != 1 {
			return nil, fmt.Errorf("cannot tell which subnet inventory belongs to %s (%d on its host)", name, len(urls))
		}
		used[urls[0]] = true
		state := Active
		if runtimes[name].Cordoned {
			state = Cordoned
		}
		e := Entry{Name: name, State: state, Capacity: runtimes[name].Capacity, RuntimeURL: strings.TrimRight(runtimes[name].URL, "/"), RuntimeToken: runtimes[name].Token,
			GatewayID: g.ID, GatewayURL: strings.TrimRight(g.URL, "/"), GatewayToken: g.ControlToken, InventoryURL: urls[0]}
		if o, ok := obs[name]; ok {
			e.ObservationURL, e.ObservationToken = strings.TrimRight(o.URL, "/"), o.Token
		}
		if err := e.Validate(); err != nil {
			return nil, fmt.Errorf("worker %s: %w", name, err)
		}
		entries = append(entries, e)
	}
	for _, u := range inv {
		if !used[u] {
			return nil, errors.New("a subnet inventory url does not belong to any worker")
		}
	}
	snap := Snapshot{Entries: entries}
	for _, pair := range [][2]string{{runtimeRaw, snap.RuntimeJSON()}, {gateways, snap.GatewaysJSON()}, {observation, snap.ObservationJSON()}, {inventory, snap.InventoryJSON()}} {
		if !sameJSON(pair[0], pair[1]) {
			return nil, errors.New("the imported registry would not mean the same as the current settings (a field this registry does not model?); nothing imported")
		}
	}
	return entries, nil
}

func hostOf(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

func sameJSON(a, b string) bool {
	empty := func(s string) bool { s = strings.TrimSpace(s); return s == "" || s == "{}" || s == "[]" }
	if empty(a) && empty(b) {
		return true
	}
	var x, y any
	if json.Unmarshal([]byte(a), &x) != nil || json.Unmarshal([]byte(b), &y) != nil {
		return false
	}
	if xs, ok := x.([]any); ok { // the inventory list is a set
		ys, _ := y.([]any)
		sortAny(xs)
		sortAny(ys)
	}
	return reflect.DeepEqual(x, y)
}

func sortAny(v []any) {
	sort.Slice(v, func(i, j int) bool { return fmt.Sprint(v[i]) < fmt.Sprint(v[j]) })
}
