package sandbox

import "testing"

func TestSandboxBeginDestroyFencesGeneration(t *testing.T) {
	s, err := NewSandbox("sb", "rev", "sysbox")
	if err != nil {
		t.Fatal(err)
	}
	old := s.Generation()
	generation, err := s.BeginDestroy()
	if err != nil {
		t.Fatal(err)
	}
	if generation != old+1 || s.Generation() != old+1 || s.State() != SandboxDestroying {
		t.Fatalf("expected fenced destroying state, got generation=%d state=%s", s.Generation(), s.State())
	}
	if _, err := s.BeginDestroy(); err != ErrInvalidTransition {
		t.Fatalf("duplicate destroy error = %v", err)
	}
}

func TestSandboxDestroyTerminalTransitionsAreFenced(t *testing.T) {
	s, _ := NewSandbox("sb", "rev", "sysbox")
	generation, _ := s.BeginDestroy()
	if err := s.MarkDestroyed(generation - 1); err != ErrGenerationMismatch {
		t.Fatalf("stale success = %v", err)
	}
	if err := s.MarkDestroyFailed(generation, "provider timeout"); err != nil {
		t.Fatal(err)
	}
	if s.State() != SandboxDestroyFailed {
		t.Fatalf("state = %s", s.State())
	}
	if err := s.MarkDestroyed(generation); err != ErrInvalidTransition {
		t.Fatalf("late success = %v", err)
	}
}
