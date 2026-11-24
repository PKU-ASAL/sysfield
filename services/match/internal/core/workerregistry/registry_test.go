package workerregistry

import (
	"strings"
	"testing"
)

const (
	tokA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	tokB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func entry(name, host string, state State) Entry {
	return Entry{Name: name, State: state, RuntimeURL: "http://" + host + ":39876", RuntimeToken: tokA, GatewayID: "gateway-" + name,
		GatewayURL: "http://" + host + ":39881", GatewayToken: tokB, ObservationURL: "http://" + host + ":39883", ObservationToken: tokA + "x",
		InventoryURL: "http://" + host + ":39892/network-subnets"}
}

func TestTransitionsAreExactlyTheAllowedOnes(t *testing.T) {
	allowed := map[[2]State]bool{{Pending, Active}: true, {Active, Cordoned}: true, {Cordoned, Active}: true, {Cordoned, Retired}: true}
	all := []State{Pending, Active, Cordoned, Retired}
	for _, from := range all {
		for _, to := range all {
			if got := CanTransition(from, to); got != allowed[[2]State{from, to}] {
				t.Errorf("%s -> %s: got %v", from, to, got)
			}
		}
	}
}

func TestPendingWorkersAreInNoConsumersView(t *testing.T) {
	s := Snapshot{Entries: []Entry{entry("worker-a", "10.0.0.2", Active), entry("worker-b", "10.0.0.3", Pending)}}
	for name, got := range map[string]string{"sysbox": s.RuntimeJSON(), "gateways": s.GatewaysJSON(), "observation": s.ObservationJSON(), "inventory": s.InventoryJSON()} {
		if strings.Contains(got, "worker-b") || strings.Contains(got, "10.0.0.3") {
			t.Errorf("%s shows a pending worker: %s", name, got)
		}
	}
}

func TestCordonedAndRetiredAreRenderedCordonedAndStayVisible(t *testing.T) {
	s := Snapshot{Entries: []Entry{entry("worker-a", "10.0.0.2", Active), entry("worker-b", "10.0.0.3", Cordoned), entry("worker-c", "10.0.0.4", Retired)}}
	got := s.RuntimeJSON()
	if strings.Contains(strings.SplitN(got, "worker-b", 2)[0], `"cordoned"`) || strings.Count(got, `"cordoned":true`) != 2 {
		t.Fatalf("only the cordoned and retired workers are cordoned: %s", got)
	}
	if !strings.Contains(s.InventoryJSON(), "10.0.0.4") || !strings.Contains(s.GatewaysJSON(), "worker-c") {
		t.Fatal("a retired worker must stay in the gateway and inventory views: its resources may still exist")
	}
}

func TestFromEnvironmentRoundTrips(t *testing.T) {
	src := Snapshot{Entries: []Entry{entry("worker-a", "10.0.0.2", Active), entry("worker-b", "10.0.0.3", Cordoned)}}
	src.Entries[1].Capacity = 4
	got, err := FromEnvironment(src.RuntimeJSON(), src.GatewaysJSON(), src.ObservationJSON(), src.InventoryJSON())
	if err != nil || len(got) != 2 {
		t.Fatalf("%v %d", err, len(got))
	}
	if got[1].State != Cordoned || got[1].Capacity != 4 || got[0].State != Active {
		t.Fatalf("state or capacity lost: %+v", got)
	}
}

func TestFromEnvironmentRefusesWhatItCannotReproduceWithoutQuotingTokens(t *testing.T) {
	s := Snapshot{Entries: []Entry{entry("worker-a", "10.0.0.2", Active)}}
	cases := map[string][4]string{
		"unknown gateway field": {s.RuntimeJSON(), strings.Replace(s.GatewaysJSON(), `"id"`, `"region":"x","id"`, 1), s.ObservationJSON(), s.InventoryJSON()},
		"no gateway":            {s.RuntimeJSON(), "{}", s.ObservationJSON(), s.InventoryJSON()},
		"stray inventory":       {s.RuntimeJSON(), s.GatewaysJSON(), s.ObservationJSON(), `["http://10.0.0.2:39892/network-subnets","http://10.9.9.9:39892/network-subnets"]`},
		"nothing":               {"", "", "", ""},
		"not json":              {"{", "{}", "{}", "[]"},
	}
	for name, in := range cases {
		_, err := FromEnvironment(in[0], in[1], in[2], in[3])
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		if strings.Contains(err.Error(), tokA) || strings.Contains(err.Error(), tokB) {
			t.Errorf("%s: the error quotes a token: %v", name, err)
		}
	}
}

func TestAJoinRecordBecomesAPendingEntryAndNothingUnknownIsDropped(t *testing.T) {
	good := `{"schema":1,"name":"worker-n","sysbox":{"url":"http://10.0.0.7:39876/","token":"` + tokA + `"},"gateway":{"id":"gateway-worker-n","url":"http://10.0.0.7:39881","control_token":"` + tokB + `"},"observation":{"url":"http://10.0.0.7:39883","token":"` + tokA + `x"},"inventory_url":"http://10.0.0.7:39892/network-subnets"}`
	e, err := FromJoin([]byte(good))
	if err != nil || e.State != Pending || e.RuntimeURL != "http://10.0.0.7:39876" || e.ObservationURL == "" {
		t.Fatalf("%+v %v", e, err)
	}
	for name, bad := range map[string]string{
		"unknown field":    strings.Replace(good, `"name"`, `"region":"x","name"`, 1),
		"old schema":       strings.Replace(good, `"schema":1`, `"schema":2`, 1),
		"bad name":         strings.Replace(good, "worker-n", "no good", 1),
		"no gateway":       strings.Replace(good, `"gateway":{"id":"gateway-worker-n","url":"http://10.0.0.7:39881","control_token":"`+tokB+`"},`, "", 1),
		"half observation": strings.Replace(good, `,"token":"`+tokA+`x"`, "", 1),
		"junk":             "{",
	} {
		if _, err := FromJoin([]byte(bad)); err == nil {
			t.Errorf("%s: accepted", name)
		} else if strings.Contains(err.Error(), tokA) || strings.Contains(err.Error(), tokB) {
			t.Errorf("%s: the error quotes a token", name)
		}
	}
}

func TestNamedInventoryKeysEveryServingWorkerByNameAndKeepsRetiredOnes(t *testing.T) {
	s := Snapshot{Entries: []Entry{entry("worker-a", "10.0.0.2", Active), entry("worker-b", "10.0.0.3", Retired), entry("worker-c", "10.0.0.4", Pending)}}
	got := s.InventoryNamedJSON()
	for _, want := range []string{`"worker-a":"http://10.0.0.2:39892/network-subnets"`, `"worker-b":"http://10.0.0.3:39892/network-subnets"`} {
		if !strings.Contains(got, want) {
			t.Errorf("%s lacks %s", got, want)
		}
	}
	if strings.Contains(got, "worker-c") {
		t.Errorf("a pending worker is not an inventory source: %s", got)
	}
}

const joinBase = `{"schema":1,"name":"worker-n","sysbox":{"url":"http://10.0.0.7:39876","token":"` + tokA + `"},"gateway":{"id":"gateway-worker-n","url":"http://10.0.0.7:39881","control_token":"` + tokB + `"},"inventory_url":"http://10.0.0.7:39892/network-subnets"`

func TestTheSLASectionOfAJoinRecordIsTheWorkersBlackboxAndItsAbsenceMeansNoSLA(t *testing.T) {
	with, err := FromJoin([]byte(joinBase + `,"sla":{"blackbox_url":"http://10.0.0.7:9115/"}}`))
	if err != nil || with.BlackboxURL != "http://10.0.0.7:9115" {
		t.Fatalf("%+v %v", with, err)
	}
	without, err := FromJoin([]byte(joinBase + `}`))
	if err != nil || without.BlackboxURL != "" {
		t.Fatalf("an older join record means no SLA: %+v %v", without, err)
	}
	for name, bad := range map[string]string{
		"not a url":       `,"sla":{"blackbox_url":"nonsense"}}`,
		"has a path":      `,"sla":{"blackbox_url":"http://10.0.0.7:9115/probe"}}`,
		"has credentials": `,"sla":{"blackbox_url":"http://u:p@10.0.0.7:9115"}}`,
		"unknown in sla":  `,"sla":{"blackbox_url":"http://10.0.0.7:9115","token":"x"}}`,
		"empty section":   `,"sla":{}}`,
		"wrong scheme":    `,"sla":{"blackbox_url":"ftp://10.0.0.7:9115"}}`,
	} {
		if _, err := FromJoin([]byte(joinBase + bad)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestTheRuntimeListCarriesAWorkersBlackboxOnlyWhenItHasOne(t *testing.T) {
	a := entry("worker-a", "10.0.0.2", Active)
	a.BlackboxURL = "http://10.0.0.2:9115"
	s := Snapshot{Entries: []Entry{a, entry("worker-b", "10.0.0.3", Active)}}
	got := s.RuntimeJSON()
	if !strings.Contains(got, `"blackbox":"http://10.0.0.2:9115"`) {
		t.Errorf("worker-a's probe is missing: %s", got)
	}
	if strings.Count(got, "blackbox") != 1 {
		t.Errorf("a worker without one must not carry the key: %s", got)
	}
}
