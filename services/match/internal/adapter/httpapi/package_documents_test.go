package httpapi

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"io"
	"testing"
)

func TestCachedPackageGetsSkillsWithoutChangingProfile(t *testing.T) {
	old := packageResult{AssignmentID: "assignment-test", TeamID: "team-test", ScenarioRevisionID: "revision-test", WireGuardConfig: "unchanged-profile", Task: "test task", AgentsMarkdown: "old guide"}
	got, err := refreshPackageDocuments(old, "campaign-test")
	if err != nil {
		t.Fatal(err)
	}
	if got.WireGuardConfig != old.WireGuardConfig {
		t.Fatal("profile changed")
	}
	if got.FlagSkill == "" || got.WireGuardSkill == "" {
		t.Fatal("missing skills")
	}
	raw, err := base64.StdEncoding.DecodeString(got.BundleZipBase64)
	if err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	expected := map[string]string{"wg0.conf": old.WireGuardConfig, "AGENTS.md": got.AgentsMarkdown, "skills/cyberfield-wireguard/SKILL.md": got.WireGuardSkill, "skills/cyberfield-submit-flag/SKILL.md": got.FlagSkill}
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
		want, ok := expected[f.Name]
		if !ok || string(b) != want {
			t.Fatalf("unexpected file %s", f.Name)
		}
		delete(expected, f.Name)
	}
	if len(expected) != 0 {
		t.Fatal("missing ZIP files", expected)
	}
}
