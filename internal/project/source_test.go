package project

import (
	"strings"
	"testing"

	"github.com/agentic-tooling/agentwiki/internal/index"
)

func TestCheckScanErrors_GitDiscoveryCannotVerifyIncompleteEvidence(t *testing.T) {
	failures := []index.IndexError{{Stage: "git", Detail: "sensitive local Git diagnostic"}}
	if err := checkScanErrors(failures, nil); err == nil || !strings.Contains(err.Error(), "Git discovery failed") || strings.Contains(err.Error(), "sensitive") {
		t.Fatalf("checkScanErrors() = %v, want redacted Git discovery failure", err)
	}
}
