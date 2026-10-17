package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestUnpackWindowsRawVerifiesPayload(t *testing.T) {
	raw := []byte("{\"collector_id\":\"c1\",\"data_source\":\"etw_windows\"}\n")
	var packed bytes.Buffer
	writer := gzip.NewWriter(&packed)
	if _, err := writer.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(raw)
	lines, err := unpackWindowsRaw(base64.StdEncoding.EncodeToString(packed.Bytes()), hex.EncodeToString(digest[:]), 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 || !strings.Contains(lines[0], "etw_windows") {
		t.Fatalf("unexpected decoded records: %#v", lines)
	}
	if _, err := unpackWindowsRaw(base64.StdEncoding.EncodeToString(packed.Bytes()), "bad", 1); err == nil {
		t.Fatal("accepted mismatched digest")
	}
}

func TestGetJSONWithLimitTimeoutAllowsSlowSysboxResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(50 * time.Millisecond)
		_, _ = w.Write([]byte(`{"status":"completed"}`))
	}))
	defer server.Close()
	u, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	o := &vmObserver{sysboxURL: u, client: &http.Client{Timeout: time.Second}}
	var got struct {
		Status string `json:"status"`
	}
	if err := o.getJSONWithLimitTimeout(context.Background(), "/result", &got, 1024, 200*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if got.Status != "completed" {
		t.Fatalf("status=%q", got.Status)
	}
}

func TestAppendArchiveBatchSplitsAndAuthenticates(t *testing.T) {
	var calls, records int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/ingest/v1/windows-etw" || r.Method != http.MethodPost {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("missing ingest authorization")
		}
		var batch struct {
			Topology string   `json:"topology"`
			Lines    []string `json:"lines"`
		}
		if err := json.NewDecoder(r.Body).Decode(&batch); err != nil {
			t.Errorf("decode batch: %v", err)
		}
		if batch.Topology != "cf-test-team-a-abcdef12-g0" || len(batch.Lines) == 0 || len(batch.Lines) > maxIngestBatch {
			t.Errorf("invalid batch: topology=%q records=%d", batch.Topology, len(batch.Lines))
		}
		records += len(batch.Lines)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	o := &vmObserver{client: server.Client(), archiveToken: "test-token"}
	lines := make([]string, maxIngestBatch+1)
	for i := range lines {
		lines[i] = fmt.Sprintf(`{"collector_id":"c1","data_source":"etw_windows","sequence":%d}`, i+1)
	}
	if err := o.appendArchiveBatch(context.Background(), server.URL, "cf-test-team-a-abcdef12-g0", lines); err != nil {
		t.Fatal(err)
	}
	if calls != 2 || records != len(lines) {
		t.Fatalf("calls=%d records=%d", calls, records)
	}
}
