package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/agentic-tooling/agentwiki/internal/harness"
	"github.com/agentic-tooling/agentwiki/internal/update"
)

const architectureFixturePage = ".agentwiki/wiki/architecture.md"

func TestE2ESectionedArchitectureAssemblesRepairsAndSwitchesStrategy(t *testing.T) {
	repo, log := architectureSectionsRepo(t)
	repo.mustRun("generate")
	assertModuleProseCalls(t, log, "single initial\n")
	configureSectionedArchitecture(repo)
	if plan := diagramUpdatePlan(t, repo); !planPageHasReason(plan, "architecture.md", "generator_version_changed", "architecture-sections/v1") {
		t.Fatalf("strategy transition did not plan architecture: %+v", plan.Pages)
	}
	t.Setenv("FAKE_SECTION_MODE", "repair")
	repo.mustRun("update", "--timeout", "3s")
	assertModuleProseCalls(t, log, "Summary initial\nKey Components initial\nData Flow initial\nData Flow repair\nGaps initial\n")
	page := repo.read(architectureFixturePage)
	var headings []string
	for _, line := range strings.Split(page, "\n") {
		if strings.HasPrefix(line, "#") {
			headings = append(headings, line)
		}
	}
	want := []string{"# Architecture", "## Summary", "## Key Components", "## Data Flow", "## Gaps", "## Evidence"}
	if !slices.Equal(headings, want) || strings.Count(page, "- `main.go:1-3`") != 1 || strings.Contains(page, "REJECTED-SECTION-CANARY") {
		t.Fatalf("assembled page = %s", page)
	}
	repo.mustRun("verify", "--strict")
	if !diagramUpdatePlan(t, repo).AlreadyCurrent {
		t.Fatal("sectioned update left a pending plan")
	}
	assertSectionAudits(t, repo, "3s", 5)

	const cfg = ".agentwiki/config.yaml"
	repo.write(cfg, strings.Replace(repo.read(cfg), `architecture_strategy: "sectioned"`, `architecture_strategy: "single"`, 1))
	if plan := diagramUpdatePlan(t, repo); !planPageHasReason(plan, "architecture.md", "generator_version_changed", "architecture/v1") {
		t.Fatalf("reverse strategy transition did not plan architecture: %+v", plan.Pages)
	}
	repo.mustRun("update")
	assertModuleProseCalls(t, log, "single initial\n")
}

func TestE2ESectionedArchitectureUpdateRechecksUncitedEvidence(t *testing.T) {
	repo, log := architectureSectionsRepo(t)
	configureSectionedArchitecture(repo)
	const cfg = ".agentwiki/config.yaml"
	repo.write(cfg, strings.Replace(repo.read(cfg), `style: "none"`, `style: "relative"`, 1))
	repo.write("handlers.go", "package main\nimport \"net/http\"\nfunc setup() {\n}\n")
	t.Setenv("FAKE_SECTION_MODE", "route")
	repo.mustRun("generate")
	const calls = "Summary initial\nKey Components initial\nData Flow initial\nGaps initial\n"
	assertModuleProseCalls(t, log, calls)
	if page := repo.read(architectureFixturePage); !strings.Contains(page, "No conclusions from the selected index evidence.") || strings.Contains(page, "handlers.go") {
		t.Fatalf("expected the initial Data Flow to omit the uncited file: %s", page)
	}
	if !diagramUpdatePlan(t, repo).AlreadyCurrent {
		t.Fatal("unchanged linked output planned section regeneration")
	}
	repo.write("handlers.go", "package main\nimport \"net/http\"\nfunc setup() {\nhttp.HandleFunc(\"/health\", hello)\n}\nfunc hello(http.ResponseWriter, *http.Request) {}\n")
	if plan := diagramUpdatePlan(t, repo); !planPageHasReason(plan, "architecture.md", "section_evidence_changed", "architecture.md") {
		t.Fatalf("uncited route change did not plan architecture regeneration: %+v", plan.Pages)
	}
	repo.mustRun("update")
	assertModuleProseCalls(t, log, calls)
	if page := repo.read(architectureFixturePage); !strings.Contains(page, "observed health route") || !strings.Contains(page, "handlers.go:4-4") {
		t.Fatalf("regenerated Data Flow did not use the new route: %s", page)
	}
	if !diagramUpdatePlan(t, repo).AlreadyCurrent {
		t.Fatal("repeat update still has changes")
	}
	repo.mustRun("verify", "--strict")
}

func TestE2ESectionedArchitectureRedactsClaudeProviderErrors(t *testing.T) {
	for _, failedAttempt := range []string{"initial", "repair"} {
		t.Run(failedAttempt, func(t *testing.T) {
			repo := newE2ERepo(t)
			repo.write("main.go", "package main\n\nfunc main() {}\n")
			repo.mustRun("init", "--harness", "claude")
			configureSectionedArchitecture(repo)
			dir := t.TempDir()
			source := `#!/bin/sh
set -eu
if [ "$1" = --version ]; then
  printf '%s\n' 'fake claude 1.0'
  exit 0
fi
prompt=$(cat)
section=$(printf '%s\n' "$prompt" | sed -n 's/^Requested section: //p')
attempt=initial
case "$prompt" in *'Repair the rejected fragment'*) attempt=repair ;; esac
if [ "$section" = "Data Flow" ]; then
  if [ "$attempt" = "$FAKE_CLAUDE_FAILED_ATTEMPT" ]; then
    printf '%s\n' '{"is_error":true,"result":"PROVIDER-ERROR-CANARY"}'
  else
    printf '%b\n' '{"result":"INVALID-DRAFT-CANARY cites \140missing.go:1-2\140."}'
  fi
else
  printf '%b\n' '{"result":"The selected evidence identifies the entry point \140main.go:1-3\140."}'
fi
`
			if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(source), 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("FAKE_CLAUDE_FAILED_ATTEMPT", failedAttempt)
			stdout, stderr, code := repo.run("generate")
			if code != 1 || !strings.Contains(stderr, "architecture section Data Flow") || !strings.Contains(stderr, "provider request failed") {
				t.Fatalf("generate code=%d, stderr=%q, want Data Flow failure", code, stderr)
			}
			assertRedacted := func(name, content string) {
				t.Helper()
				if strings.Contains(content, "PROVIDER-ERROR-CANARY") || strings.Contains(content, "INVALID-DRAFT-CANARY") {
					t.Fatalf("untrusted section output leaked into %s", name)
				}
			}
			assertRedacted("CLI output", stdout+stderr)
			failedAudits := 0
			wantAttempt := 1
			if failedAttempt == "repair" {
				wantAttempt = 2
			}
			for name, audit := range snapshotTree(t, filepath.Join(repo.root, ".agentwiki", "runs")) {
				assertRedacted(name, audit.Content)
				if !strings.HasSuffix(name, "/result.json") {
					continue
				}
				var record harness.RunRecord
				if err := json.Unmarshal([]byte(audit.Content), &record); err != nil {
					t.Fatal(err)
				}
				if record.Section != "Data Flow" || record.Validation != "not_run" {
					continue
				}
				failedAudits++
				if record.Attempt != wantAttempt || record.Error != "provider request failed" {
					t.Fatalf("unexpected failure audit: %+v", record)
				}
			}
			if failedAudits != 1 {
				t.Fatalf("found %d provider failure audits, want 1", failedAudits)
			}
		})
	}
}

func TestE2ESectionedArchitectureFailureKeepsCommittedWikiAndIndex(t *testing.T) {
	for _, command := range []string{"generate", "update"} {
		t.Run(command, func(t *testing.T) {
			repo, log := architectureSectionsRepo(t)
			repo.mustRun("generate")
			repo.write("main.go", "package main\n\nfunc main() {}\nfunc Earlier() {}\n")
			repo.mustRun("update")
			assertModuleProseCalls(t, log, "single initial\nsingle initial\n")
			configureSectionedArchitecture(repo)
			repo.write("main.go", "package main\n\nfunc main() {}\nfunc Proposed() {}\n")
			t.Setenv("FAKE_SECTION_MODE", "reject")
			before := sectionArtifacts(t, repo.root)
			if _, stderr, code := repo.run(command); code != 1 || !strings.Contains(stderr, "architecture section Data Flow") {
				t.Fatalf("Run(%s) code=%d stderr=%q, want a rejected section", command, code, stderr)
			}
			assertModuleProseCalls(t, log, "Summary initial\nKey Components initial\nData Flow initial\nData Flow repair\n")
			if after := sectionArtifacts(t, repo.root); !treeEqual(before, after) {
				t.Fatalf("%s changed the index, wiki, dependencies, or update state after a failed section", command)
			}
			assertSectionAudits(t, repo, "5m0s", 4)
			repo.mustRun("verify", "--strict")
		})
	}
}

func TestE2ESectionedArchitectureFirstFailureLeavesNoPartialWiki(t *testing.T) {
	repo, log := architectureSectionsRepo(t)
	configureSectionedArchitecture(repo)
	t.Setenv("FAKE_SECTION_MODE", "reject")
	before := sectionArtifacts(t, repo.root)
	if _, stderr, code := repo.run("generate"); code != 1 || !strings.Contains(stderr, "architecture section Data Flow") {
		t.Fatalf("initial generation code=%d stderr=%q", code, stderr)
	}
	if after := sectionArtifacts(t, repo.root); !treeEqual(before, after) {
		t.Fatal("failed first generation left partial index or wiki files")
	}
	assertModuleProseCalls(t, log, "Summary initial\nKey Components initial\nData Flow initial\nData Flow repair\n")
}

func architectureSectionsRepo(t *testing.T) (*e2eRepo, string) {
	t.Helper()
	repo := newE2ERepo(t)
	repo.write("main.go", "package main\n\nfunc main() {}\n")
	repo.mustRun("init", "--harness", "codex")
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	script := `#!/bin/sh
set -eu
if [ "$1" = --version ]; then
  printf '%s\n' 'fake codex 1.0'
  exit 0
fi
prompt=$(cat)
section=$(printf '%s\n' "$prompt" | sed -n 's/^Requested section: //p')
attempt=initial
case "$prompt" in *'Repair the rejected fragment'*) attempt=repair ;; esac
printf '%s %s\n' "${section:-single}" "$attempt" >> "$FAKE_SECTION_CALLS"
case "${FAKE_SECTION_MODE-}/$section/$attempt" in
  'route/Data Flow/'*)
    case "$prompt" in
      *'"/health"'*) printf '%b\n' 'The observed health route is registered here \140handlers.go:4-4\140.' ;;
      *) printf '%s\n' 'No conclusions from the selected index evidence.' ;;
    esac
    exit 0 ;;
  'repair/Data Flow/initial'|'reject/Data Flow/'*)
    printf '%b\n' 'REJECTED-SECTION-CANARY \140omitted.go:1-2\140.'
    exit 0 ;;
esac
if [ -z "$section" ]; then
  printf '%s\n' '# Architecture' '' '## Summary' ''
fi
printf '%b\n' 'The selected evidence identifies the entry point \140main.go:1-3\140.'
`
	if err := os.WriteFile(filepath.Join(dir, "codex"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_SECTION_CALLS", log)
	t.Setenv("FAKE_SECTION_MODE", "")
	return repo, log
}

func configureSectionedArchitecture(repo *e2eRepo) {
	repo.t.Helper()
	const cfg = ".agentwiki/config.yaml"
	repo.write(cfg, strings.Replace(repo.read(cfg), `architecture_strategy: "single"`, `architecture_strategy: "sectioned"`, 1))
}

func sectionArtifacts(t *testing.T, root string) map[string]treeEntry {
	t.Helper()
	files := snapshotTree(t, filepath.Join(root, ".agentwiki"))
	for name := range files {
		if strings.HasPrefix(name, "runs/") {
			delete(files, name)
		}
	}
	return files
}

func assertSectionAudits(t *testing.T, repo *e2eRepo, timeout string, wantRecords int) {
	t.Helper()
	runs := snapshotTree(t, filepath.Join(repo.root, ".agentwiki", "runs"))
	count, rejected := 0, 0
	for name, result := range runs {
		if !strings.HasSuffix(name, "/result.json") {
			continue
		}
		var record harness.RunRecord
		if err := json.Unmarshal([]byte(result.Content), &record); err != nil {
			t.Fatal(err)
		}
		if record.Section == "" {
			continue
		}
		count++
		prompt := runs[strings.TrimSuffix(name, "result.json")+"prompt.md"].Content
		if record.PromptBytes <= 0 || record.PromptBytes > 24_000 || record.PromptBytes != len(prompt) ||
			!strings.Contains(result.Content, `"duration_ms"`) || record.Timeout != timeout ||
			!strings.Contains(prompt, "Requested section: "+record.Section) || record.Attempt < 1 || record.Attempt > 2 {
			t.Fatalf("invalid section audit: %+v", record)
		}
		if record.Validation == "failed" {
			rejected++
			if !strings.Contains(record.Markdown, "redacted") {
				t.Fatal("failed section was not redacted")
			}
		} else if record.Validation != "passed" {
			t.Fatalf("unknown validation status %q", record.Validation)
		}
		if strings.Contains(result.Content, "REJECTED-SECTION-CANARY") || strings.Contains(prompt, "REJECTED-SECTION-CANARY") {
			t.Fatal("invalid section text was written to an audit")
		}
	}
	if count != wantRecords || rejected == 0 {
		t.Fatalf("found %d section records (%d rejected), want %d with a rejection", count, rejected, wantRecords)
	}
	if _, err := update.LoadDependencies(filepath.Join(repo.root, ".agentwiki")); err != nil {
		t.Fatalf("read committed dependency state: %v", err)
	}
}
