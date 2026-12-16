package wiki

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/index"
	"github.com/agentic-tooling/agentwiki/internal/scanner"
	"github.com/agentic-tooling/agentwiki/internal/update"
	"github.com/agentic-tooling/agentwiki/internal/verify"
)

func TestApplyUpdateCommitsDeterministicPagesAndBaseline(t *testing.T) {
	root, cfg := scannedDependencyFixture(t)
	if _, err := GenerateNone(context.Background(), GenerateOptions{Root: root, Config: cfg}); err != nil {
		t.Fatal(err)
	}
	baseDir := filepath.Join(root, cfg.WikiDir)
	previous, err := index.Load(baseDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() {}\n\nfunc changed() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	current, err := scanner.Collect(context.Background(), scanner.Options{Root: root, Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	dependencies, err := update.LoadDependencies(baseDir)
	if err != nil {
		t.Fatal(err)
	}
	plan := buildTestPlan(t, baseDir, previous, current, dependencies, cfg.Harness)
	if plan.AlreadyCurrent || len(plan.Pages) == 0 {
		t.Fatalf("plan = %#v, want affected deterministic pages", plan)
	}
	now := time.Date(2026, 7, 12, 17, 0, 0, 0, time.UTC)
	result, err := ApplyUpdate(context.Background(), UpdateOptions{
		Root: root, Config: cfg, Current: current, Plan: plan, Dependencies: dependencies, DependencyValid: true, Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.EvaluatedPages) == 0 || len(result.ChangedPages) == 0 || !result.Verification.OK {
		t.Fatalf("result = %#v", result)
	}
	persisted, err := index.Load(baseDir)
	if err != nil {
		t.Fatal(err)
	}
	if persisted.State.IndexHash != plan.IndexHashAfter {
		t.Fatalf("persisted hash = %s, want %s", persisted.State.IndexHash, plan.IndexHashAfter)
	}
	state, err := update.LoadSuccessfulState(baseDir)
	if err != nil {
		t.Fatal(err)
	}
	if state.IndexHash != plan.IndexHashAfter || state.UpdatedAt != now.Format(time.RFC3339) || len(state.PageOutputs) != 3 {
		t.Fatalf("successful state = %#v", state)
	}
	report, err := verify.Run(verify.Options{Root: root, Config: cfg})
	if err != nil || !report.OK {
		t.Fatalf("final verify report = %#v, err = %v", report, err)
	}
	if stages, _ := filepath.Glob(filepath.Join(baseDir, ".update-stage-*")); len(stages) != 0 {
		t.Fatalf("staging directories remain: %v", stages)
	}
}

func TestApplyUpdatePreservesByteIdenticalPageMtime(t *testing.T) {
	root, cfg := scannedDependencyFixture(t)
	if _, err := GenerateNone(context.Background(), GenerateOptions{Root: root, Config: cfg}); err != nil {
		t.Fatal(err)
	}
	baseDir := filepath.Join(root, cfg.WikiDir)
	dependencies, err := update.LoadDependencies(baseDir)
	if err != nil {
		t.Fatal(err)
	}
	for i := range dependencies.Pages {
		if dependencies.Pages[i].Page == "quickstart.md" {
			dependencies.Pages[i].Generator = "quickstart/old"
		}
	}
	if err := update.WriteDependencies(baseDir, dependencies); err != nil {
		t.Fatal(err)
	}
	previous, err := index.Load(baseDir)
	if err != nil {
		t.Fatal(err)
	}
	knownTime := time.Date(2026, 7, 12, 12, 0, 0, 0, time.UTC)
	pagePath := filepath.Join(baseDir, "wiki", "quickstart.md")
	if err := os.Chtimes(pagePath, knownTime, knownTime); err != nil {
		t.Fatal(err)
	}
	plan := buildTestPlan(t, baseDir, previous, previous.Snapshot(), dependencies, cfg.Harness)
	if len(plan.Pages) != 1 || plan.Pages[0].Page != "quickstart.md" {
		t.Fatalf("plan pages = %#v, want quickstart generator drift", plan.Pages)
	}
	result, err := ApplyUpdate(context.Background(), UpdateOptions{
		Root: root, Config: cfg, Current: previous.Snapshot(), Plan: plan, Dependencies: dependencies, DependencyValid: true,
		Now: func() time.Time { return time.Date(2026, 7, 12, 18, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.EvaluatedPages) != 1 || len(result.ChangedPages) != 0 {
		t.Fatalf("result = %#v, want evaluated byte-identical page", result)
	}
	info, err := os.Stat(pagePath)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(knownTime) {
		t.Fatalf("page mtime = %v, want %v", info.ModTime(), knownTime)
	}
	updated, err := update.LoadDependencies(baseDir)
	if err != nil {
		t.Fatal(err)
	}
	if dependencyByPage(t, updated, "quickstart.md").Generator != quickstartGenerator {
		t.Fatalf("dependency state was not advanced: %#v", updated)
	}
}

func TestApplyUpdateVerificationFailureLeavesFinalArtifactsUnchanged(t *testing.T) {
	root, cfg := scannedDependencyFixture(t)
	if _, err := GenerateNone(context.Background(), GenerateOptions{Root: root, Config: cfg}); err != nil {
		t.Fatal(err)
	}
	baseDir := filepath.Join(root, cfg.WikiDir)
	if err := os.WriteFile(filepath.Join(baseDir, "wiki", "broken.md"), []byte("Broken: `missing.go:1-2`\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	previous, err := index.Load(baseDir)
	if err != nil {
		t.Fatal(err)
	}
	dependencies, err := update.LoadDependencies(baseDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() {}\n\nfunc changed() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	current, err := scanner.Collect(context.Background(), scanner.Options{Root: root, Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	plan := buildTestPlan(t, baseDir, previous, current, dependencies, cfg.Harness)
	before := snapshotArtifacts(t, baseDir)
	_, err = ApplyUpdate(context.Background(), UpdateOptions{
		Root: root, Config: cfg, Current: current, Plan: plan, Dependencies: dependencies, DependencyValid: true,
	})
	if err == nil {
		t.Fatal("ApplyUpdate succeeded with a broken staged wiki")
	}
	after := snapshotArtifacts(t, baseDir)
	if !reflect.DeepEqual(after, before) {
		t.Fatal("final AgentWiki artifacts changed after verification failure")
	}
	if _, err := update.LoadSuccessfulState(baseDir); !os.IsNotExist(err) {
		t.Fatalf("successful state error = %v, want not created", err)
	}
}

func TestApplyUpdateRegeneratesHarnessPageAndRecordsRun(t *testing.T) {
	root, cfg := scannedDependencyFixture(t)
	cfg.Harness = "fake"
	oldMarkdown := "# Architecture\n\n## Summary\n\nOld behavior: `main.go:1-3`.\n"
	if _, err := GenerateHarness(context.Background(), HarnessOptions{Root: root, Config: cfg, Harness: fakeHarness{markdown: oldMarkdown}}); err != nil {
		t.Fatal(err)
	}
	baseDir := filepath.Join(root, cfg.WikiDir)
	previous, err := index.Load(baseDir)
	if err != nil {
		t.Fatal(err)
	}
	dependencies, err := update.LoadDependencies(baseDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() {}\n\nfunc changed() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	current, err := scanner.Collect(context.Background(), scanner.Options{Root: root, Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	plan := buildTestPlan(t, baseDir, previous, current, dependencies, cfg.Harness)
	newMarkdown := "# Architecture\n\n## Summary\n\nNew behavior: `main.go:1-5`.\n"
	result, err := ApplyUpdate(context.Background(), UpdateOptions{
		Root: root, Config: cfg, Current: current, Plan: plan, Dependencies: dependencies, DependencyValid: true,
		Harness: fakeHarness{markdown: newMarkdown},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !containsString(result.ChangedPages, ArchitecturePage) {
		t.Fatalf("changed pages = %v, want architecture", result.ChangedPages)
	}
	content, err := os.ReadFile(filepath.Join(baseDir, "wiki", ArchitecturePage))
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != newMarkdown {
		t.Fatalf("architecture = %q, want regenerated page", content)
	}
	results, err := filepath.Glob(filepath.Join(baseDir, "runs", "*", "result.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Fatalf("run results = %v, want initial generation and update", results)
	}
}

func TestApplyUpdateRepairsInvalidHarnessDraftBeforeCommit(t *testing.T) {
	root, cfg := scannedDependencyFixture(t)
	cfg.Harness = "fake"
	oldMarkdown := "# Architecture\n\n## Summary\n\nOld behavior: `main.go:1-3`.\n"
	if _, err := GenerateHarness(context.Background(), HarnessOptions{Root: root, Config: cfg, Harness: fakeHarness{markdown: oldMarkdown}}); err != nil {
		t.Fatal(err)
	}
	baseDir := filepath.Join(root, cfg.WikiDir)
	previous, err := index.Load(baseDir)
	if err != nil {
		t.Fatal(err)
	}
	dependencies, err := update.LoadDependencies(baseDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() {}\n\nfunc changed() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	current, err := scanner.Collect(context.Background(), scanner.Options{Root: root, Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	plan := buildTestPlan(t, baseDir, previous, current, dependencies, cfg.Harness)
	repaired := "# Architecture\n\n## Summary\n\nRepaired behavior: `main.go:1-5`.\n"
	fake := &sequenceHarness{markdown: []string{
		"# Architecture\n\n## Summary\n\nInvalid behavior: `main.go:18-58`.\n",
		repaired,
	}}

	result, err := ApplyUpdate(context.Background(), UpdateOptions{
		Root: root, Config: cfg, Current: current, Plan: plan, Dependencies: dependencies, DependencyValid: true, Harness: fake, Model: "update-model", Timeout: 13 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if fake.calls != 2 {
		t.Fatalf("harness calls = %d, want update initial plus repair", fake.calls)
	}
	for i := 0; i < 2; i++ {
		if fake.models[i] != "update-model" {
			t.Fatalf("models = %#v, want update-model for both update attempts", fake.models)
		}
		if fake.timeouts[i] != 13*time.Second {
			t.Fatalf("timeouts = %#v, want 13s for both update attempts", fake.timeouts)
		}
	}
	if !containsString(result.ChangedPages, ArchitecturePage) {
		t.Fatalf("changed pages = %v, want architecture", result.ChangedPages)
	}
	content, err := os.ReadFile(filepath.Join(baseDir, "wiki", ArchitecturePage))
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != repaired {
		t.Fatalf("architecture = %q, want repaired page", content)
	}
	results := harnessResultFiles(t, baseDir)
	if len(results) != 3 {
		t.Fatalf("run results = %v, want initial generation plus update initial/repair", results)
	}
	if record := readFileString(t, results[1]); !strings.Contains(record, `"purpose": "initial"`) || !strings.Contains(record, "[redacted: raw harness output is not persisted]") {
		t.Fatalf("update initial record = %q, want redacted failed attempt", record)
	}
	if record := readFileString(t, results[2]); !strings.Contains(record, `"purpose": "repair"`) || !strings.Contains(record, "Repaired behavior") {
		t.Fatalf("update repair record = %q, want successful repair", record)
	}
}

func TestApplyUpdateRepeatedInvalidHarnessOutputLeavesFinalArtifactsUnchanged(t *testing.T) {
	root, cfg := scannedDependencyFixture(t)
	cfg.Harness = "fake"
	oldMarkdown := "# Architecture\n\n## Summary\n\nOld behavior: `main.go:1-3`.\n"
	if _, err := GenerateHarness(context.Background(), HarnessOptions{Root: root, Config: cfg, Harness: fakeHarness{markdown: oldMarkdown}}); err != nil {
		t.Fatal(err)
	}
	baseDir := filepath.Join(root, cfg.WikiDir)
	previous, err := index.Load(baseDir)
	if err != nil {
		t.Fatal(err)
	}
	dependencies, err := update.LoadDependencies(baseDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() {}\n\nfunc changed() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	current, err := scanner.Collect(context.Background(), scanner.Options{Root: root, Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	plan := buildTestPlan(t, baseDir, previous, current, dependencies, cfg.Harness)
	before := snapshotFinalArtifacts(t, baseDir)
	fake := &sequenceHarness{markdown: []string{
		"# Architecture\n\n## Summary\n\nInvalid behavior: `missing.go:1-2`.\n",
		"# Architecture\n\n## Summary\n\nStill invalid: `missing.go:1-2`.\n",
	}}

	_, err = ApplyUpdate(context.Background(), UpdateOptions{
		Root: root, Config: cfg, Current: current, Plan: plan, Dependencies: dependencies, DependencyValid: true, Harness: fake,
	})
	if err == nil {
		t.Fatal("ApplyUpdate succeeded with repeated invalid harness output")
	}
	if fake.calls != 2 {
		t.Fatalf("harness calls = %d, want exactly one repair", fake.calls)
	}
	after := snapshotFinalArtifacts(t, baseDir)
	if !reflect.DeepEqual(after, before) {
		t.Fatal("final AgentWiki artifacts changed after failed harness repair")
	}
	page, err := os.ReadFile(filepath.Join(baseDir, "wiki", ArchitecturePage))
	if err != nil {
		t.Fatal(err)
	}
	if string(page) != oldMarkdown {
		t.Fatalf("architecture = %q, want previous page", page)
	}
}

func TestApplyUpdateAlreadyCurrentDoesNotInvokeHarness(t *testing.T) {
	fake := &sequenceHarness{markdown: []string{"# Architecture\n\nShould not run `main.go:1-1`.\n"}}

	result, err := ApplyUpdate(context.Background(), UpdateOptions{
		Root:    t.TempDir(),
		Plan:    update.Plan{AlreadyCurrent: true},
		Harness: fake,
	})
	if err != nil {
		t.Fatal(err)
	}
	if fake.calls != 0 {
		t.Fatalf("harness calls = %d, want no-op update to skip harness", fake.calls)
	}
	if len(result.EvaluatedPages) != 0 || len(result.ChangedPages) != 0 {
		t.Fatalf("result = %#v, want empty no-op result", result)
	}
}

func TestApplyUpdateRollsBackWhenHarnessAuditCannotBeRecorded(t *testing.T) {
	root, cfg := scannedDependencyFixture(t)
	cfg.Harness = "fake"
	oldMarkdown := "# Architecture\n\n## Summary\n\nOld behavior: `main.go:1-3`.\n"
	if _, err := GenerateHarness(context.Background(), HarnessOptions{Root: root, Config: cfg, Harness: fakeHarness{markdown: oldMarkdown}}); err != nil {
		t.Fatal(err)
	}
	baseDir := filepath.Join(root, cfg.WikiDir)
	previous, err := index.Load(baseDir)
	if err != nil {
		t.Fatal(err)
	}
	dependencies, err := update.LoadDependencies(baseDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() {}\n\nfunc changed() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	current, err := scanner.Collect(context.Background(), scanner.Options{Root: root, Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	plan := buildTestPlan(t, baseDir, previous, current, dependencies, cfg.Harness)
	if err := os.RemoveAll(filepath.Join(baseDir, "runs")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "runs"), []byte("not a directory\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := snapshotArtifacts(t, baseDir)
	_, err = ApplyUpdate(context.Background(), UpdateOptions{
		Root: root, Config: cfg, Current: current, Plan: plan, Dependencies: dependencies, DependencyValid: true,
		Harness: fakeHarness{markdown: "# Architecture\n\n## Summary\n\nNew behavior: `main.go:1-5`.\n"},
	})
	if err == nil {
		t.Fatal("ApplyUpdate succeeded when harness audit could not be recorded")
	}
	after := snapshotArtifacts(t, baseDir)
	if !reflect.DeepEqual(after, before) {
		t.Fatal("final AgentWiki artifacts changed after audit-write rollback")
	}
	if _, err := update.LoadSuccessfulState(baseDir); !os.IsNotExist(err) {
		t.Fatalf("successful state error = %v, want rolled back removal", err)
	}
}

func TestManagedArtifactHelpersRejectSymlinks(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "outside.md")
	if err := os.WriteFile(target, []byte("outside\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wikiDir := filepath.Join(root, "wiki")
	if err := os.MkdirAll(wikiDir, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(wikiDir, "linked.md")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := snapshotFile(link); err == nil {
		t.Fatal("snapshotFile followed a symlink")
	}
	if _, err := loadWikiPages(wikiDir); err == nil {
		t.Fatal("loadWikiPages followed a symlink")
	}
	content, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "outside\n" {
		t.Fatalf("symlink target changed: %q", content)
	}
}

func buildTestPlan(t *testing.T, baseDir string, previous index.Loaded, current index.Snapshot, dependencies update.DependencyState, harnessName string) update.Plan {
	t.Helper()
	outputs := make(map[string]string, len(dependencies.Pages))
	for _, dependency := range dependencies.Pages {
		content, err := os.ReadFile(filepath.Join(baseDir, "wiki", dependency.Page))
		if err != nil {
			t.Fatal(err)
		}
		outputs[dependency.Page] = update.HashBytes(content)
	}
	plan, err := update.BuildPlan(update.PlanOptions{
		Previous: previous, Current: current, Dependencies: dependencies.Pages, CurrentGenerators: GeneratorVersions([]index.Snapshot{previous.Snapshot(), current}, config.Default()), ModuleOptions: ModuleOptions(config.Default()),
		CurrentHarness: harnessName, CurrentPageOutputs: outputs,
	})
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

type artifactEntry struct {
	Content string
	Mode    fs.FileMode
	ModTime time.Time
}

func snapshotArtifacts(t *testing.T, root string) map[string]artifactEntry {
	t.Helper()
	result := map[string]artifactEntry{}
	err := filepath.WalkDir(root, func(file string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		content, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, file)
		if err != nil {
			return err
		}
		result[filepath.ToSlash(rel)] = artifactEntry{Content: string(content), Mode: info.Mode(), ModTime: info.ModTime()}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func snapshotFinalArtifacts(t *testing.T, root string) map[string]artifactEntry {
	t.Helper()
	artifacts := snapshotArtifacts(t, root)
	for name := range artifacts {
		if strings.HasPrefix(name, "runs/") || strings.HasPrefix(name, ".update-stage-") {
			delete(artifacts, name)
		}
	}
	return artifacts
}
