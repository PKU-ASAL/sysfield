package httpapi

import (
	"strings"
	"testing"
)

func TestPortalPackageDocumentsAreSelfContained(t *testing.T) {
	files, err := portalPackageDocuments("https://portal.example.test", "cf_portal_token", "campaign-1", "team-1")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		".env",
		"AGENTS.md",
		"skills/sysfield-portal-ops/SKILL.md",
		"skills/sysfield-portal-ops/reference/status.md",
		"skills/sysfield-portal-ops/reference/switch.md",
		"skills/sysfield-portal-ops/reference/download-package.md",
		"skills/sysfield-portal-ops/reference/submit-flag.md",
		"skills/sysfield-portal-ops/reference/reset.md",
		"skills/sysfield-portal-ops/scripts/sysfield_portal.py",
	} {
		if _, ok := files[name]; !ok {
			t.Fatalf("missing %s", name)
		}
	}
	for name := range files {
		if strings.HasPrefix(name, "skills/") && strings.HasSuffix(name, "/SKILL.md") && name != "skills/sysfield-portal-ops/SKILL.md" {
			t.Fatalf("portal package must contain exactly one skill, found %s", name)
		}
	}
	env := files[".env"]
	if !strings.Contains(env, "SYSFIELD_BASE_URL=https://portal.example.test") || !strings.Contains(env, "SYSFIELD_PORTAL_TOKEN=cf_portal_token") {
		t.Fatalf("unexpected .env: %q", env)
	}
	if !strings.Contains(env, "不要提交") || !strings.Contains(env, "赛题环境") {
		t.Fatalf(".env missing leak warning: %q", env)
	}
	agents := files["AGENTS.md"]
	for _, want := range []string{"campaign-1", "team-1", "SYSFIELD_PORTAL_TOKEN", "不能外泄", "浏览器 cookie", "sysfield-portal-ops"} {
		if !strings.Contains(agents, want) {
			t.Fatalf("AGENTS.md missing %q", want)
		}
	}
	skill := files["skills/sysfield-portal-ops/SKILL.md"]
	for _, want := range []string{"reference/status.md", "reference/switch.md", "reference/download-package.md", "reference/submit-flag.md", "reference/reset.md", "scripts/sysfield_portal.py", "明确同意", "不能外泄"} {
		if !strings.Contains(skill, want) {
			t.Fatalf("SKILL.md missing %q", want)
		}
	}
	switchRef := files["skills/sysfield-portal-ops/reference/switch.md"]
	for _, want := range []string{"明确同意", "--confirm", "409"} {
		if !strings.Contains(switchRef, want) {
			t.Fatalf("switch reference missing %q", want)
		}
	}
	resetRef := files["skills/sysfield-portal-ops/reference/reset.md"]
	for _, want := range []string{"明确同意", "不得", "--confirm", "Idempotency-Key"} {
		if !strings.Contains(resetRef, want) {
			t.Fatalf("reset reference missing %q", want)
		}
	}
	submitRef := files["skills/sysfield-portal-ops/reference/submit-flag.md"]
	for _, want := range []string{"submit", "correct", "already_solved"} {
		if !strings.Contains(submitRef, want) {
			t.Fatalf("submit reference missing %q", want)
		}
	}
}

func TestPortalPackageScriptIsStandardLibraryOnly(t *testing.T) {
	files, err := portalPackageDocuments("https://portal.example.test", "cf_portal_token", "campaign-1", "team-1")
	if err != nil {
		t.Fatal(err)
	}
	script := files["skills/sysfield-portal-ops/scripts/sysfield_portal.py"]
	for _, want := range []string{"import argparse", "import urllib.request", "SYSFIELD_PORTAL_TOKEN", "--confirm", "Idempotency-Key"} {
		if !strings.Contains(script, want) {
			t.Fatalf("script missing %q", want)
		}
	}
	for _, forbidden := range []string{"import requests", "pip install", "sysfield_session", "Cookie"} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("script contains %q", forbidden)
		}
	}
}

func TestPortalPackageDoesNotUseBrowserSession(t *testing.T) {
	files, err := portalPackageDocuments("https://portal.example.test", "cf_portal_token", "campaign-1", "team-1")
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		if strings.Contains(body, "sysfield_session") || strings.Contains(body, "Cookie") {
			t.Fatalf("%s instructs the agent to use a browser cookie", name)
		}
	}
}
