package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/update"
	"github.com/agentic-tooling/agentwiki/internal/wiki"
)

func TestE2ECitationStyleChangesRelinkFullWikiWithoutHarness(t *testing.T) {
	repo := newE2ERepo(t)
	const wikiDir = "docs/team/wiki-state"
	const repository = "https://github.example/owner/repo"
	repo.write(".gitignore", wikiDir+"/\n.agentwiki/\n")
	repo.write("a/a.go", moduleA)
	repo.write("b/b.go", moduleB)
	repo.write("main.go", "package main\n\nfunc main() {}\n")
	repo.write("routes.ts", "router.get('/items', list);\n")
	repo.commit("citation links fixture")
	log := installModuleProseFake(t)
	t.Setenv("AGENTWIKI_MODULE_MODE", "link-b")
	t.Setenv("AGENTWIKI_ARCHITECTURE_LINK", "yes")
	repo.mustRun("init", "--wiki-dir", wikiDir, "--harness", "codex")
	repo.mustRun("generate")
	assertModuleProseCalls(t, log, "architecture.md initial\nmodules/a.md initial\nmodules/b.md initial\n")
	baseDir := filepath.Join(repo.root, filepath.FromSlash(wikiDir))
	pages := []string{"index.md", "quickstart.md", "source-map.md", wiki.ArchitecturePage, "modules/a.md", "modules/b.md"}
	original := make(map[string]string, len(pages))
	readPage := func(page string) string { return repo.read(wikiDir + "/wiki/" + page) }
	for _, page := range pages {
		original[page] = readPage(page)
	}
	if !strings.Contains(original[wiki.ArchitecturePage], "[`main.go:1-3`](https://example.org/source)") {
		t.Fatal("architecture fixture is missing its original citation link")
	}
	head := citationDependency(t, baseDir, "modules/a.md").SourceHead
	if head == "" {
		t.Fatal("expected a fixture Git head")
	}
	setStyle := func(style string) {
		cfg, err := config.Load(filepath.Join(baseDir, "config.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		cfg.Links = config.Links{Style: style, RepoURL: repository}
		if err := config.Write(filepath.Join(baseDir, "config.yaml"), cfg); err != nil {
			t.Fatal(err)
		}
	}
	const citation = "`a/a.go:1-2`"
	for _, style := range []string{config.LinkRelative, config.LinkGitHub, config.LinkObsidian, config.LinkNone, config.LinkGitHub} {
		setStyle(style)
		stdout, _ := repo.mustRun("update", "--plan", "--json")
		var plan update.Plan
		if err := json.Unmarshal([]byte(stdout), &plan); err != nil {
			t.Fatal(err)
		}
		for _, page := range pages {
			if !planPageHasReason(plan, page, "links_style_changed", style) {
				t.Errorf("%s is missing a link-style reason in %+v", page, plan.Pages)
			}
		}
		repo.mustRun("update")
		assertModuleProseCalls(t, log, "")
		repo.mustRun("verify", "--strict")
		stdout, _ = repo.mustRun("update", "--plan")
		if !strings.Contains(stdout, "already current") {
			t.Fatalf("second %s plan = %q", style, stdout)
		}
		switch style {
		case config.LinkRelative:
			if !strings.Contains(readPage("modules/a.md"), "["+citation+"](../../../../../a/a.go#L1-L2)") ||
				!strings.Contains(readPage(wiki.ArchitecturePage), "[`main.go:1-3`](../../../../main.go#L1-L3)") {
				t.Fatal("relative link is not rooted at the custom wiki page")
			}
		case config.LinkGitHub:
			if !strings.Contains(readPage("modules/a.md"), "["+citation+"]("+repository+"/blob/"+head+"/a/a.go#L1-L2)") {
				t.Fatal("GitHub link does not match the page's source head")
			}
		case config.LinkObsidian:
			if !strings.Contains(readPage("index.md"), "[[modules/a]]") ||
				!strings.Contains(readPage(wiki.ArchitecturePage), "[[modules/b|Module B]]") ||
				!strings.Contains(readPage("modules/a.md"), "[[a/a.go|"+citation+"]]") {
				t.Fatal("Obsidian citation or wiki link is missing")
			}
		case config.LinkNone:
			for _, page := range pages {
				if readPage(page) != original[page] {
					t.Errorf("returning to links.style none changed the original %s bytes", page)
				}
			}
		}
	}

	repo.write("b/b.go", moduleB+"\nfunc NewSymbol() {}\n")
	repo.commit("change only B")
	repo.mustRun("update")
	assertModuleProseCalls(t, log, "modules/b.md initial\n")
	moduleA := citationDependency(t, baseDir, "modules/a.md")
	moduleB := citationDependency(t, baseDir, "modules/b.md")
	if moduleA.SourceHead != head || moduleB.SourceHead == head || !strings.Contains(readPage("modules/a.md"), "/blob/"+head+"/a/a.go") ||
		!strings.Contains(readPage("modules/b.md"), "/blob/"+moduleB.SourceHead+"/b/b.go") {
		t.Fatal("selective update changed a retained pin or failed to pin the regenerated module")
	}
	stdout, _ := repo.mustRun("update", "--plan")
	if !strings.Contains(stdout, "already current") {
		t.Fatalf("plan after selective GitHub update = %q", stdout)
	}

	setStyle(config.LinkObsidian)
	repo.mustRun("update")
	assertModuleProseCalls(t, log, "")
	if err := os.Remove(filepath.Join(repo.root, "b", "b.go")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENTWIKI_MODULE_MODE", "normal")
	repo.mustRun("update")
	assertModuleProseCalls(t, log, "architecture.md initial\n")
	repo.mustRun("verify", "--strict")
}

func citationDependency(t *testing.T, baseDir, page string) update.PageDependency {
	t.Helper()
	state, err := update.LoadDependencies(baseDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, dependency := range state.Pages {
		if dependency.Page == page {
			return dependency
		}
	}
	t.Fatalf("dependency for %s is missing", page)
	return update.PageDependency{}
}
