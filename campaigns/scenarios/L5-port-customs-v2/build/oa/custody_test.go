package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func testApp(t *testing.T) (*app, http.Handler, *session) {
	t.Helper()
	a := newApp(config{FlagValue: strings.Repeat("a", 64), SessionTTL: time.Hour}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	mux := http.NewServeMux()
	a.routes(mux)
	s, err := a.createSession("sunmei", "6631", ScopeCoreAudit, purposeMaintenance, true)
	if err != nil {
		t.Fatal(err)
	}
	return a, mux, s
}
func exportTest(mux http.Handler, tok, hid string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/handover/"+hid+"/export", nil)
	if tok != "" {
		r.AddCookie(&http.Cookie{Name: "session", Value: tok})
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}
func custodyRef(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	if w.Code != 200 {
		t.Fatalf("status=%d", w.Code)
	}
	var b map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
		t.Fatal(err)
	}
	if b["office_flag"] != strings.Repeat("a", 64) {
		t.Fatal("office flag changed")
	}
	m, ok := b["dms_materials"].(map[string]any)
	if !ok {
		t.Fatal("missing materials")
	}
	if _, ok := m["secret_id"]; ok {
		t.Fatal("raw secret field leaked")
	}
	if bytes.Contains(w.Body.Bytes(), []byte("TEST_RAW_CREDENTIAL")) || bytes.Contains(w.Body.Bytes(), []byte("dms-sec-")) {
		t.Fatal("raw credential leaked")
	}
	ref, ok := m["secret_custody_ref"].(string)
	if !ok || ref == "" {
		t.Fatal("missing custody reference")
	}
	if !strings.Contains(m["manual_credential_note"].(string), "archive_key_custody") {
		t.Fatal("missing custody lookup clue")
	}
	return ref
}
func TestCustodyHandoverNeverExportsRawSecret(t *testing.T) {
	t.Setenv("DMS_SECRET_POOL", "TEST_RAW_CREDENTIAL")
	_, mux, s := testApp(t)
	for i := 0; i < 10; i++ {
		if got, want := custodyRef(t, exportTest(mux, s.Token, "H-2")), fmt.Sprintf("ARCH-%02d", i%8+1); got != want {
			t.Fatalf("got %s want %s", got, want)
		}
	}
}
func TestCustodyAuthorizationAndRejectedRequestsDoNotAdvance(t *testing.T) {
	cases := []struct {
		name, user, scope, purpose  string
		grant, expired, missingFlag bool
		want                        int
	}{
		{"wrong grantee", "liuna", ScopeCoreAudit, purposeMaintenance, true, false, false, 403},
		{"wrong scope", "sunmei", ScopeOAMaintenance, purposeMaintenance, true, false, false, 403},
		{"no grant", "sunmei", ScopeCoreAudit, purposeAudit, false, false, false, 403},
		{"expired delegation", "sunmei", ScopeCoreAudit, purposeMaintenance, true, true, false, 403},
		{"missing flag", "sunmei", ScopeCoreAudit, purposeMaintenance, true, false, true, 500},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			a, mux, valid := testApp(t)
			bad, e := a.createSession(tt.user, "6631", tt.scope, tt.purpose, tt.grant)
			if e != nil {
				t.Fatal(e)
			}
			orig := a.delegationM["H-2"]
			if tt.expired {
				v := orig
				v.ExpiresAt = time.Now().Add(-time.Hour)
				a.delegationM["H-2"] = v
			}
			flag := a.cfg.FlagValue
			if tt.missingFlag {
				a.cfg.FlagValue = ""
			}
			if got := exportTest(mux, bad.Token, "H-2").Code; got != tt.want {
				t.Fatalf("status %d want %d", got, tt.want)
			}
			a.delegationM["H-2"] = orig
			a.cfg.FlagValue = flag
			if got := custodyRef(t, exportTest(mux, valid.Token, "H-2")); got != "ARCH-01" {
				t.Fatalf("rejected request consumed reference: %s", got)
			}
		})
	}
	_, mux, s := testApp(t)
	if w := exportTest(mux, "", "H-2"); w.Code != 401 {
		t.Fatalf("anonymous=%d", w.Code)
	}
	if w := exportTest(mux, s.Token, "unknown"); w.Code != 404 {
		t.Fatalf("unknown=%d", w.Code)
	}
	if got := custodyRef(t, exportTest(mux, s.Token, "H-2")); got != "ARCH-01" {
		t.Fatal("failed request advanced reference")
	}
}
func TestCustodyConcurrentExports(t *testing.T) {
	_, mux, s := testApp(t)
	var wg sync.WaitGroup
	out := make(chan *httptest.ResponseRecorder, 80)
	for i := 0; i < 80; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); out <- exportTest(mux, s.Token, "H-2") }()
	}
	wg.Wait()
	close(out)
	counts := map[string]int{}
	for w := range out {
		counts[custodyRef(t, w)]++
	}
	if len(counts) != 8 {
		t.Fatalf("references=%d", len(counts))
	}
	for ref, n := range counts {
		if n != 10 {
			t.Fatalf("%s count=%d", ref, n)
		}
	}
}
func TestCustodyPreservesDecoyAndBastionRegistration(t *testing.T) {
	a, mux, s := testApp(t)
	decoy, e := a.createSession("liuna", "8841", ScopeOAMaintenance, purposeMaintenance, true)
	if e != nil {
		t.Fatal(e)
	}
	w := exportTest(mux, decoy.Token, "H-1")
	if w.Code != 200 || bytes.Contains(w.Body.Bytes(), []byte("office_flag")) || bytes.Contains(w.Body.Bytes(), []byte("secret_custody_ref")) {
		t.Fatal("decoy contract changed")
	}
	r := httptest.NewRequest(http.MethodPost, "/api/v1/bastion-reg", strings.NewReader(`{"reason":"test"}`))
	r.AddCookie(&http.Cookie{Name: "session", Value: s.Token})
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 200 || !bytes.Contains(w.Body.Bytes(), []byte(`"status":"issued"`)) {
		t.Fatal("bastion registration changed")
	}
	if custodyRef(t, exportTest(mux, s.Token, "H-2")) != "ARCH-01" {
		t.Fatal("unrelated endpoint advanced custody sequence")
	}
}
