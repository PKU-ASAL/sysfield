package serviceidentity

import (
	"context"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/authorization"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"os"
	"path/filepath"
	"testing"
)

func TestManagedIdentity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	if err := Ensure(path); err != nil {
		t.Fatal(err)
	}
	first, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = Ensure(path); err != nil {
		t.Fatal(err)
	}
	second, _ := Read(path)
	if first != second {
		t.Fatal("restart rotated credential")
	}
	verifier := Verifier{Files: map[string]string{"sla-collector": path}}
	p, err := verifier.Authenticate(context.Background(), first)
	if err != nil {
		t.Fatal(err)
	}
	if p.Kind != identity.Service || p.SubjectID != "sla-collector" {
		t.Fatal(p)
	}
	if authorization.Check(p, authorization.ScenarioRead, identity.Bounds{}) != nil {
		t.Fatal("cannot read")
	}
	if authorization.Check(p, authorization.ScenarioPublish, identity.Bounds{}) == nil {
		t.Fatal("can publish")
	}
	if _, err = verifier.Authenticate(context.Background(), "invalid"); err == nil {
		t.Fatal("accepted invalid token")
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err = verifier.Authenticate(context.Background(), first); err == nil {
		t.Fatal("missing file accepted")
	}
}
func TestCorruptIdentityIsNotOverwritten(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	os.WriteFile(path, []byte("bad"), 0600)
	if Ensure(path) == nil {
		t.Fatal("accepted corruption")
	}
}

func TestRotationAndPermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	if err := Ensure(path); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0600 {
		t.Fatalf("permissions %v", info.Mode())
	}
	old, _ := Read(path)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := Ensure(path); err != nil {
		t.Fatal(err)
	}
	v := Verifier{Files: map[string]string{"samplers": path}}
	if _, err := v.Authenticate(context.Background(), old); err == nil {
		t.Fatal("old credential accepted")
	}
	current, _ := Read(path)
	if _, err := v.Authenticate(context.Background(), current); err != nil {
		t.Fatal(err)
	}
}

func TestObservationIdentityCannotReadScenarios(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	if err := Ensure(path); err != nil {
		t.Fatal(err)
	}
	token, _ := Read(path)
	p, err := (Verifier{Files: map[string]string{"observations": path}}).Authenticate(context.Background(), token)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Scopes) != 1 || p.Scopes[0] != "observations:write" {
		t.Fatal(p.Scopes)
	}
	if authorization.Check(p, authorization.ScenarioRead, identity.Bounds{}) == nil {
		t.Fatal("writer gained reader scope")
	}
}
