package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/agentic-tooling/agentwiki/internal/render"
	"github.com/agentic-tooling/agentwiki/internal/update"
	"github.com/agentic-tooling/agentwiki/internal/wiki"
)

func TestE2EModuleProseScopesGenerationAndDiscardsRejectedFragment(t *testing.T) {
	repo := moduleRepo(t, true)
	log := installModuleProseFake(t)
	t.Setenv("AGENTWIKI_MODULE_MODE", "reject")
	before := snapshotTree(t, filepath.Join(repo.root, ".agentwiki", "wiki"))
	stdout, stderr, code := repo.run("generate", "--no-scan", "--harness", "codex", "--pages", "modules/a.md", "--json")
	if code != 2 {
		t.Fatalf("generate code=%d stdout=%s stderr=%s, want verified partial success", code, stdout, stderr)
	}
	var result wiki.GenerateResult
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(result.Pages, []string{"modules/a.md"}) || len(result.ProseDiscarded) != 1 || result.ProseDiscarded[0].Page != "modules/a.md" || !strings.Contains(result.ProseDiscarded[0].Reason, "heading") {
		t.Fatalf("result = %+v, want a's rejected heading recorded", result)
	}
	assertModuleProseCalls(t, log, "modules/a.md initial\nmodules/a.md repair\n")
	if got := repo.read(".agentwiki/wiki/modules/a.md"); !strings.Contains(got, render.OverviewPlaceholder) || strings.Contains(got, "Rejected") {
		t.Fatal("discarded module content was written")
	}
	for name, artifact := range snapshotTree(t, filepath.Join(repo.root, ".agentwiki", "wiki")) {
		if name != "modules/a.md" && before[name] != artifact {
			t.Fatalf("scoped generation changed %s", name)
		}
	}
	if audit := repo.latestRunResult(); !strings.Contains(audit, `"prose_discarded": true`) || strings.Contains(audit, "## Rejected heading") {
		t.Fatalf("discard audit = %s", audit)
	}
	repo.mustRun("verify", "--strict")

	t.Setenv("AGENTWIKI_MODULE_MODE", "empty")
	repo.mustRun("generate", "--no-scan", "--harness", "codex", "--pages", "modules/a.md")
	assertModuleProseCalls(t, log, "modules/a.md initial\nmodules/a.md repair\n")
	if got := repo.read(".agentwiki/wiki/modules/a.md"); !strings.Contains(got, "Module A overview") || strings.Contains(got, render.OverviewPlaceholder) {
		t.Fatal("repaired module prose was not written")
	}
	t.Setenv("AGENTWIKI_MODULE_MODE", "fatal")
	_, _, code = repo.run("generate", "--no-scan", "--harness", "codex", "--pages", "modules/a.md")
	if code != 1 || !strings.Contains(repo.read(".agentwiki/wiki/modules/a.md"), "Module A overview") {
		t.Fatal("harness process failure did not preserve the prior overview")
	}
	assertModuleProseCalls(t, log, "modules/a.md initial\n")

	repo.mustRun("generate", "--no-scan", "--harness", "codex", "--no-prose", "--pages", "modules/a.md")
	assertModuleProseCalls(t, log, "")
	if got := repo.read(".agentwiki/wiki/modules/a.md"); !strings.Contains(got, render.OverviewPlaceholder) {
		t.Fatal("--no-prose retained the previous overview")
	}
	repo.write(".agentwiki/wiki/modules/a.md", repo.read(".agentwiki/wiki/modules/a.md")+"\n`a/a.go` — `One` func (`b/b.go:3-3`)\n")
	stdout, _, code = repo.run("verify", "--strict", "--json")
	if code != 1 || !strings.Contains(stdout, "citation_outside_module") {
		t.Fatalf("strict verify code=%d stdout=%s, want module citation error", code, stdout)
	}
}

func TestE2EProseImageValidationRepairsArchitectureAndModules(t *testing.T) {
	repo := moduleRepo(t, false)
	repo.write("main.go", "package main\n\nfunc main() {}\n")
	repo.write(diagramWiki+"assets/logo.svg", "fixture logo")
	log := installModuleProseFake(t)
	t.Setenv("AGENTWIKI_MODULE_MODE", "image-repair")
	for _, page := range []string{"architecture.md", "modules/a.md"} {
		repo.mustRun("generate", "--harness", "codex", "--pages", page)
		assertModuleProseCalls(t, log, page+" initial\n"+page+" repair\n")
		if body := repo.read(diagramWiki + page); !strings.Contains(body, "assets/logo.svg") || strings.Contains(body, "missing.svg") {
			t.Fatalf("expected repaired image in %s, got %s", page, body)
		}
	}
	t.Setenv("AGENTWIKI_MODULE_MODE", "image-discard")
	stdout, stderr, code := repo.run("generate", "--harness", "codex", "--pages", "modules/a.md", "--json")
	if code != 2 || !strings.Contains(stdout, "image file is missing") {
		t.Fatalf("generate code=%d stdout=%s stderr=%s, want a discarded overview", code, stdout, stderr)
	}
	assertModuleProseCalls(t, log, "modules/a.md initial\nmodules/a.md repair\n")
	if body := repo.read(diagramWiki + "modules/a.md"); !strings.Contains(body, render.OverviewPlaceholder) || strings.Contains(body, "missing.svg") {
		t.Fatal("discarded image was written into the module")
	}
	repo.mustRun("verify", "--strict")
}

func TestE2EModuleProseUpdateRetiresLinksFromCachedOverviews(t *testing.T) {
	for _, harnessName := range []string{"none", "codex"} {
		t.Run(harnessName, func(t *testing.T) {
			repo := moduleRepo(t, true)
			log := installModuleProseFake(t)
			repo.write("a/a.go", moduleA+"\nfunc Six() {}\nfunc Seven() {}\n")
			repo.mustRun("generate")
			t.Setenv("AGENTWIKI_MODULE_MODE", "module-link-b")
			repo.mustRun("generate", "--no-scan", "--harness", "codex", "--pages", "modules/a.md")
			assertModuleProseCalls(t, log, "modules/a.md initial\n")
			const page = ".agentwiki/wiki/modules/a.md"
			if got := repo.read(page); !strings.Contains(got, "[Module B](b.md)") {
				t.Fatal("fixture overview is missing its link to module B")
			}
			const cfg = ".agentwiki/config.yaml"
			settings := strings.Replace(repo.read(cfg), "  max_pages: 40", "  max_pages: 1", 1)
			repo.write(cfg, strings.Replace(settings, `harness: "none"`, `harness: "`+harnessName+`"`, 1))
			t.Setenv("AGENTWIKI_MODULE_MODE", "normal")
			stdout, _ := repo.mustRun("update", "--plan", "--json")
			var plan update.Plan
			if err := json.Unmarshal([]byte(stdout), &plan); err != nil {
				t.Fatal(err)
			}
			if !planPageHasReason(plan, "modules/a.md", "page_link_target_removed", "modules/b.md") {
				t.Errorf("pages = %+v, want module A's retired link to be planned", plan.Pages)
			}
			stdout, _ = repo.mustRun("update", "--json")
			var result wiki.UpdateResult
			if err := json.Unmarshal([]byte(stdout), &result); err != nil {
				t.Fatal(err)
			}
			got := repo.read(page)
			if strings.Contains(got, "[Module B](b.md)") {
				t.Fatal("cached overview retained a broken module link")
			}
			if harnessName == "none" {
				assertModuleProseCalls(t, log, "")
				if !strings.Contains(got, render.OverviewPlaceholder) || len(result.ProseDiscarded) != 1 || result.ProseDiscarded[0].Page != "modules/a.md" {
					t.Fatalf("expected a discarded overview and verified placeholder, got %+v", result.ProseDiscarded)
				}
			} else {
				assertModuleProseCalls(t, log, "modules/a.md initial\n")
				if !strings.Contains(got, "Module A overview") || len(result.ProseDiscarded) != 0 {
					t.Fatal("module A was not regenerated cleanly")
				}
			}
			repo.mustRun("verify", "--strict")
			stdout, _ = repo.mustRun("update", "--plan")
			if !strings.Contains(stdout, "already current") {
				t.Fatalf("second update plan = %q", stdout)
			}
		})
	}
}

func TestE2EModuleProseUpdateInvokesOnlyAffectedHarnessRequests(t *testing.T) {
	repo := moduleRepo(t, true)
	log := installModuleProseFake(t)
	const cfg = ".agentwiki/config.yaml"
	repo.write(cfg, strings.Replace(repo.read(cfg), `harness: "none"`, `harness: "codex"`, 1))
	repo.write("go.mod", "module example.com/prosefixture\n")
	repo.write("main.go", "package main\n\nfunc main() {}\n")
	t.Setenv("AGENTWIKI_MODULE_MODE", "link-b")
	repo.mustRun("generate")
	assertModuleProseCalls(t, log, "architecture.md initial\nmodules/a.md initial\nmodules/b.md initial\n")

	repo.write("a/new.go", "package a\n\nimport _ \"example.com/prosefixture/b\"\n\nfunc New() {}\n")
	repo.mustRun("update")
	assertModuleProseCalls(t, log, "modules/a.md initial\n")
	if got := repo.read(".agentwiki/wiki/modules/b.md"); !strings.Contains(got, "Module B overview") || !strings.Contains(got, "[a](a.md)") {
		t.Fatal("the incoming edge update failed to preserve module B's prose")
	}

	repo.write(cfg, strings.Replace(repo.read(cfg), "  include_unexported: false", "  include_unexported: true", 1))
	repo.mustRun("update")
	assertModuleProseCalls(t, log, "")
	if got := repo.read(".agentwiki/wiki/modules/a.md"); !strings.Contains(got, "Module A overview") || !strings.Contains(got, "Unexported symbols") {
		t.Fatal("rendering config update failed to preserve module A's prose")
	}

	repo.write("main.go", "package main\n\nfunc main() { println(\"changed\") }\n")
	repo.mustRun("update")
	assertModuleProseCalls(t, log, "architecture.md initial\n")

	t.Setenv("AGENTWIKI_MODULE_MODE", "normal")
	repo.write(cfg, strings.Replace(repo.read(cfg), "  max_pages: 40", "  max_pages: 1", 1))
	repo.mustRun("update")
	assertModuleProseCalls(t, log, "architecture.md initial\n")
	repo.mustRun("verify", "--strict")
}

func installModuleProseFake(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "calls.log")
	fake := `#!/bin/sh
if [ "$1" = "--version" ]; then
  printf '%s\n' 'fake codex 1.0'
  exit 0
fi
prompt=$(cat)
page=$(printf '%s\n' "$prompt" | sed -n 's/^Requested page: //p' | head -n 1)
purpose=initial
case "$prompt" in
  *'Repair the rejected fragment'*|*'You are repairing one AgentWiki harness draft'*) purpose=repair ;;
esac
printf '%s %s\n' "$page" "$purpose" >> "$AGENTWIKI_MODULE_CALLS"
case "$page" in
  architecture.md)
    printf '%s\n' '# Architecture' ''
    if [ "$AGENTWIKI_ARCHITECTURE_LINK" = 'yes' ]; then
      printf '%b\n' 'Overview of [\140main.go:1-3\140](https://example.org/source).'
    else
      printf '%b\n' 'Overview of \140main.go:1-3\140.'
    fi
    if [ "$AGENTWIKI_MODULE_MODE" = 'link-b' ]; then
      printf '%s\n' '' '[Module B](modules/b.md)'
    fi
    case "$AGENTWIKI_MODULE_MODE/$purpose" in
      image-repair/initial) printf '%s\n' '' '![Logo](missing.svg)' ;;
      image-repair/repair) printf '%s\n' '' '![Logo](assets/logo.svg)' ;;
    esac ;;
  modules/a.md)
    case "$AGENTWIKI_MODULE_MODE/$purpose" in
      reject/initial) printf '%b\n' '\140a/a.go\140 — \140One\140 func (\140b/b.go:3-3\140)' ;;
      reject/repair) printf '%b\n' '## Rejected heading' '' 'See \140a/a.go:1-2\140.' ;;
      empty/initial) exit 0 ;;
      fatal/*) exit 9 ;;
      module-link-b/*) printf '%b\n' 'Module A overview cites \140a/a.go:1-2\140.' '' '[Module B](b.md)' ;;
      image-repair/initial|image-discard/*) printf '%b\n' 'Module A overview cites \140a/a.go:1-2\140.' '' '![Logo](missing.svg)' ;;
      image-repair/repair) printf '%b\n' 'Module A overview cites \140a/a.go:1-2\140.' '' '![Logo](../assets/logo.svg)' ;;
      *) printf '%b\n' 'Module A overview cites \140a/a.go:1-2\140.' ;;
    esac ;;
  modules/b.md) printf '%b\n' 'Module B overview cites \140b/b.go:1-2\140.' ;;
  *) exit 8 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "codex"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("AGENTWIKI_MODULE_CALLS", log)
	return log
}

func assertModuleProseCalls(t *testing.T, log, want string) {
	t.Helper()
	content, err := os.ReadFile(log)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if string(content) != want {
		t.Fatalf("harness calls = %q, want %q", content, want)
	}
	if err := os.WriteFile(log, nil, 0o644); err != nil {
		t.Fatal(err)
	}
}
