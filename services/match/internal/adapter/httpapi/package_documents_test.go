package httpapi

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"io"
	"strings"
	"testing"
)

func packageZip(t *testing.T, got packageResult) map[string]string {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(got.BundleZipBase64)
	if err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, f := range z.File {
		r, e := f.Open()
		if e != nil {
			t.Fatal(e)
		}
		b, e := io.ReadAll(r)
		r.Close()
		if e != nil {
			t.Fatal(e)
		}
		files[f.Name] = string(b)
	}
	return files
}

func TestCachedPackageGetsSkillsWithoutChangingProfile(t *testing.T) {
	old := packageResult{AssignmentID: "assignment-test", TeamID: "team-test", ScenarioRevisionID: "revision-test", WireGuardConfig: "unchanged-profile", Task: "test task", AgentsMarkdown: "old guide", AccessToken: "cf_flag_token"}
	got, err := refreshPackageDocuments(old, "campaign-test", "https://portal.example.test", true)
	if err != nil {
		t.Fatal(err)
	}
	if got.WireGuardConfig != old.WireGuardConfig {
		t.Fatal("profile changed")
	}
	if got.FlagSkill == "" || got.WireGuardSkill == "" {
		t.Fatal("missing skills")
	}
	files := packageZip(t, got)
	expected := map[string]string{
		"wg0.conf":                             old.WireGuardConfig,
		"AGENTS.md":                            got.AgentsMarkdown,
		"skills/sysfield-wireguard/SKILL.md":   got.WireGuardSkill,
		"skills/sysfield-submit-flag/SKILL.md": got.FlagSkill,
	}
	for name, want := range expected {
		if files[name] != want {
			t.Fatalf("unexpected content for %s", name)
		}
	}
	env, ok := files[".env"]
	if !ok {
		t.Fatal("missing .env")
	}
	if !strings.Contains(env, "SYSFIELD_BASE_URL=https://portal.example.test") {
		t.Fatalf(".env missing base URL: %q", env)
	}
	if !strings.Contains(env, "SYSFIELD_API_TOKEN=cf_flag_token") {
		t.Fatalf(".env missing flag token: %q", env)
	}
	if !strings.Contains(env, "不要提交") || !strings.Contains(env, "赛题环境") {
		t.Fatalf(".env missing secret-handling warning: %q", env)
	}
	if len(files) != len(expected)+1 {
		t.Fatalf("unexpected ZIP files: %v", files)
	}
}

func TestRedactedPackageOmitsCredentialMaterial(t *testing.T) {
	old := packageResult{AssignmentID: "assignment-test", TeamID: "team-test", ScenarioRevisionID: "revision-test", WireGuardConfig: "profile", Task: "test task", AccessToken: "cf_flag_token"}
	got, err := refreshPackageDocuments(old, "campaign-test", "https://portal.example.test", false)
	if err != nil {
		t.Fatal(err)
	}
	files := packageZip(t, got)
	if _, ok := files[".env"]; ok {
		t.Fatal(".env leaked into the redacted package")
	}
	for name, body := range files {
		if strings.Contains(body, "cf_flag_token") {
			t.Fatalf("token leaked into %s", name)
		}
	}
}
