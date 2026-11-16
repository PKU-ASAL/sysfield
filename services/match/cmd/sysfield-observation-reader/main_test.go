package main

import (
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationarchive"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationlink"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/observationexport"
)

var token = strings.Repeat("worker-a-link-", 4)

func environment(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func TestReaderServesThisHostsCommittedArchiveOverTheLink(t *testing.T) {
	root := t.TempDir()
	writer := observationarchive.NewWriter(root, 64<<20, 1)
	defer writer.Close()
	if err := writer.AppendBatch("cf-lab-g0", []string{`{"n":1}`, `{"n":2}`}); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfig(environment(map[string]string{"SYSFIELD_OBS_DIR": root, "SYSFIELD_OBSERVATION_LINK_TOKEN": token}))
	if err != nil {
		t.Fatal(err)
	}
	handler, err := newHandler(cfg)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	client, err := observationlink.NewClient(server.URL, token, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	stream, err := client.Open(context.Background(), "cf-lab-g0", nil, observationexport.Position{})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	var lines []string
	for {
		record, err := stream.Next(context.Background())
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, string(record.JSON))
	}
	// The archive stamps each committed line with its event identity.
	if len(lines) != 2 || !strings.Contains(lines[0], `"n":1`) || !strings.Contains(lines[1], `"n":2`) || !strings.Contains(lines[0], `"event_id"`) {
		t.Fatalf("%v", lines)
	}
	if _, err = client.Open(context.Background(), "cf-other-g0", nil, observationexport.Position{}); !errors.Is(err, observationexport.ErrNotCaptured) {
		t.Fatalf("got %v", err)
	}
}

func TestReaderRefusesToStartWithoutAnArchiveRootOrAStrongToken(t *testing.T) {
	for name, values := range map[string]map[string]string{
		"no token":   {"SYSFIELD_OBS_DIR": "/data/campaigns"},
		"weak token": {"SYSFIELD_OBS_DIR": "/data/campaigns", "SYSFIELD_OBSERVATION_LINK_TOKEN": "short"},
		"no root":    {"SYSFIELD_OBSERVATION_LINK_TOKEN": token},
		"relative":   {"SYSFIELD_OBS_DIR": "campaigns", "SYSFIELD_OBSERVATION_LINK_TOKEN": token},
	} {
		if _, err := loadConfig(environment(values)); err == nil || strings.Contains(err.Error(), token) {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestReaderListensWhereItIsToldAndDefaultsToTheLinkPort(t *testing.T) {
	base := map[string]string{"SYSFIELD_OBS_DIR": "/data/campaigns", "SYSFIELD_OBSERVATION_LINK_TOKEN": token}
	cfg, _ := loadConfig(environment(base))
	if cfg.listen != ":39883" {
		t.Fatalf("default listen %q", cfg.listen)
	}
	base["SYSFIELD_OBSERVATION_LINK_LISTEN"] = "10.0.0.2:39883"
	base["SYSFIELD_OBS_COMPRESSED_ROOT"] = "/data/archive"
	cfg, _ = loadConfig(environment(base))
	if cfg.listen != "10.0.0.2:39883" || cfg.compressedRoot != "/data/archive" {
		t.Fatalf("%+v", cfg)
	}
}
