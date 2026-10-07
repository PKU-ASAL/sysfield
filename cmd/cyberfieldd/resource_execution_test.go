package main

import (
	"strings"
	"testing"
)

func TestResourceExecutionReleaseGate(t *testing.T) {
	for _, mode := range []string{"", "legacy"} {
		if err := validateResourceExecution(mode, 1); err != nil {
			t.Fatal(err)
		}
	}
	if err := validateResourceExecution("enabled", 2); err == nil || !strings.Contains(err.Error(), "apply") {
		t.Fatalf("expected apply safety refusal: %v", err)
	}
	for _, workers := range []int{0, 2, 65} {
		if err := validateResourceExecution("legacy", workers); err == nil {
			t.Fatalf("legacy workers=%d accepted", workers)
		}
	}
	if err := validateResourceExecution("typo", 1); err == nil {
		t.Fatal("invalid mode accepted")
	}
}
