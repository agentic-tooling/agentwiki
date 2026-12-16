package wiki

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/agentic-tooling/agentwiki/internal/harness"
	"github.com/agentic-tooling/agentwiki/internal/index"
	"github.com/agentic-tooling/agentwiki/internal/modules"
)

func TestModulePromptKeepsOnlyOwnedEvidenceAndFitsRepair(t *testing.T) {
	const limit = 1400
	file := index.FileRecord{Path: "a/a.go", Kind: index.FileKindSource, Language: "Go", Lines: 20, Hash: "a"}
	module := modules.Module{Page: "modules/a.md", Files: []index.FileRecord{file}, Routes: []index.RouteRecord{
		{File: "a/a.go", Method: "GET", Path: "/owned", StartLine: 2},
		{File: "b/b.go", Method: "GET", Path: "/outside", StartLine: 2},
	}}
	module.Symbols = append(module.Symbols, index.SymbolRecord{Name: "Visible", File: file.Path, StartLine: 2, EndLine: 3, Exported: true})
	for rank := 0; rank < 120; rank++ {
		module.Symbols = append(module.Symbols, index.SymbolRecord{Name: fmt.Sprintf("private_%03d", rank), File: file.Path, StartLine: 2, EndLine: 3})
		module.Symbols = append(module.Symbols, index.SymbolRecord{Name: fmt.Sprintf("Public_%03d", rank), File: file.Path, StartLine: 2, EndLine: 3, Exported: true})
	}
	idx := index.Loaded{
		Repo:    index.RepoInfo{ReadmeSummary: strings.Repeat("資料", 200)},
		Files:   []index.FileRecord{file, {Path: "b/b.go", Lines: 20, Hash: "b"}},
		Symbols: module.Symbols,
		Imports: []index.ImportRecord{{File: "a/a.go", Target: "owned-import"}, {File: "b/b.go", Target: "outside-import"}},
	}
	prompt, truncated, err := modulePrompt(idx, module, limit)
	if err != nil {
		t.Fatal(err)
	}
	if !truncated || len(prompt) >= limit || !utf8.ValidString(prompt) {
		t.Fatalf("prompt bytes=%d truncated=%v valid UTF-8=%v", len(prompt), truncated, utf8.ValidString(prompt))
	}
	for _, expected := range []string{"Visible\t", "owned-import", "/owned"} {
		if !strings.Contains(prompt, expected) {
			t.Errorf("module evidence missing %q", expected)
		}
	}
	for _, excluded := range []string{"b/b.go", "outside-import", "/outside", "private_", "Public_119"} {
		if strings.Contains(prompt, excluded) {
			t.Errorf("module evidence included %q", excluded)
		}
	}

	fake := &moduleProseTestHarness{responses: map[string]string{module.Page: "Overview cites `a/a.go:2-3`."}, rejectInitial: true}
	_, audit, err := runHarnessWithRepair(context.Background(), fake, harness.RunRequest{Page: module.Page, Prompt: prompt, PromptTruncated: truncated}, func(markdown string) error {
		return validateModuleFragment(markdown, module, idx, nil)
	}, limit)
	if err != nil {
		t.Fatal(err)
	}
	if len(audit.attempts) != 2 || audit.attempts[1].request.Purpose != "repair" {
		t.Fatalf("attempts = %d, want one bounded repair", len(audit.attempts))
	}
	repair := audit.attempts[1].request
	if len(repair.Prompt) > limit || !repair.PromptTruncated || !strings.Contains(repair.Prompt, "Validation error") || strings.Contains(repair.Prompt, "private rejected draft") {
		t.Fatal("repair lost verifier feedback, exceeded the cap, or included the rejected draft")
	}
}

func TestModuleProseConcurrentGenerationPreservesPageBytes(t *testing.T) {
	root, cfg := goldenFixture(t, "gorepo")
	responses := map[string]string{
		ArchitecturePage:            "# Architecture\n\nRoot uses `main.go:1-2`.",
		"modules/root.md":           "Root uses `main.go:1-2`.",
		"modules/internal-store.md": "Store uses `internal/store/store.go:1-2`.",
	}
	serial := &moduleProseTestHarness{responses: responses}
	if _, err := GenerateHarness(context.Background(), HarnessOptions{Root: root, Config: cfg, Harness: serial}); err != nil {
		t.Fatal(err)
	}
	wikiDir := filepath.Join(root, cfg.WikiDir, "wiki")
	before := readWiki(t, wikiDir)
	if serial.peak != 1 || !reflect.DeepEqual(serial.started, []string{ArchitecturePage, "modules/internal-store.md", "modules/root.md"}) {
		t.Fatalf("serial peak=%d start order=%v", serial.peak, serial.started)
	}
	parallel := &moduleProseTestHarness{responses: responses, barrier: make(chan struct{})}
	cfg.HarnessConcurrency = 2
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := GenerateHarness(ctx, HarnessOptions{Root: root, Config: cfg, Harness: parallel}); err != nil {
		t.Fatal(err)
	}
	if parallel.peak != 2 || len(parallel.started) != 3 || parallel.started[0] != ArchitecturePage {
		t.Fatalf("parallel peak=%d start order=%v, want architecture before two concurrent modules", parallel.peak, parallel.started)
	}
	if after := readWiki(t, wikiDir); !reflect.DeepEqual(before, after) {
		t.Fatal("changing harness concurrency changed generated wiki bytes")
	}
}

type moduleProseTestHarness struct {
	responses     map[string]string
	barrier       chan struct{}
	rejectInitial bool
	mu            sync.Mutex
	active        int
	peak          int
	started       []string
}

func (*moduleProseTestHarness) Name() string { return "fake" }

func (*moduleProseTestHarness) Detect(context.Context) (harness.Info, error) {
	return harness.Info{Found: true}, nil
}

func (h *moduleProseTestHarness) Generate(ctx context.Context, req harness.RunRequest) (harness.RunResult, error) {
	h.mu.Lock()
	h.started = append(h.started, req.Page)
	h.active++
	h.peak = max(h.peak, h.active)
	if h.barrier != nil && h.active == 2 {
		close(h.barrier)
	}
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		h.active--
		h.mu.Unlock()
	}()
	if h.barrier != nil && req.Page != ArchitecturePage {
		select {
		case <-h.barrier:
		case <-ctx.Done():
			return harness.RunResult{}, ctx.Err()
		}
	}
	if h.rejectInitial && req.Purpose == "initial" {
		return harness.RunResult{Markdown: "private rejected draft cites `b/b.go:1-2`."}, nil
	}
	return harness.RunResult{Markdown: h.responses[req.Page]}, nil
}
