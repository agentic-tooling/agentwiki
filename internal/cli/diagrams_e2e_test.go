package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/agentic-tooling/agentwiki/internal/diagram"
	"github.com/agentic-tooling/agentwiki/internal/update"
)

const diagramWiki = ".agentwiki/wiki/"

func TestE2EImportDiagramPlansOnlyChangedArtifactsAndRepairsDrift(t *testing.T) {
	repo := moduleRepo(t, true)
	repo.mustRun("verify", "--strict")
	initial := repo.read(diagramWiki + diagram.ImportsPath)
	if strings.Contains(initial, "-->") || !strings.Contains(initial, `m_a["a"]`) || !strings.Contains(initial, `m_b["b"]`) {
		t.Fatalf("initial graph = %q, want both isolated modules", initial)
	}
	if strings.Contains(repo.read(diagramWiki+"modules/a.md"), diagram.Section) {
		t.Fatal("isolated module embedded an empty neighborhood")
	}

	repo.write("go.mod", "module example.com/diagram-demo\n")
	linked := strings.Replace(moduleA, "package a\n", "package a\n\nimport _ \"example.com/diagram-demo/b\"\n", 1)
	repo.write("a/a.go", linked)
	plan := diagramUpdatePlan(t, repo)
	wantPaths := []string{diagram.ImportsPath, diagram.ModulePath("a"), diagram.ModulePath("b")}
	if got := diagramPlanPaths(plan); !reflect.DeepEqual(got, wantPaths) {
		t.Fatalf("planned diagrams = %v, want %v", got, wantPaths)
	}
	for _, planned := range plan.Diagrams {
		if len(planned.Reasons) != 1 || planned.Reasons[0].Code != "import_edges_changed" {
			t.Fatalf("planned diagram = %+v, want import edge reason", planned)
		}
	}
	repo.mustRun("update")
	graph := repo.read(diagramWiki + diagram.ImportsPath)
	if strings.Count(graph, "m_a --> m_b") != 1 || !strings.Contains(repo.read(diagramWiki+"index.md"), "```mermaid\n"+graph+"```") {
		t.Fatalf("repo diagram or its embed is wrong:\n%s", graph)
	}
	for _, slug := range []string{"a", "b"} {
		nearby := repo.read(diagramWiki + diagram.ModulePath(slug))
		if !strings.Contains(nearby, "class m_"+slug+" subject") || !strings.Contains(repo.read(diagramWiki+"modules/"+slug+".md"), "```mermaid\n"+nearby+"```") {
			t.Fatalf("module %s lacks its styled one-hop diagram", slug)
		}
	}
	indexPage := repo.read(diagramWiki + "index.md")
	repo.write(diagramWiki+"index.md", strings.Replace(indexPage, "m_a --> m_b", "m_b --> m_a", 1))
	if stdout, _, code := repo.run("verify", "--strict", "--json"); code != 1 || !strings.Contains(stdout, "diagram_embed_mismatch") {
		t.Fatalf("strict verification code=%d, report=%s, want embed mismatch", code, stdout)
	}
	repo.write(diagramWiki+"index.md", indexPage)

	repo.write("a/a.go", strings.Replace(linked, `import _ "example.com/diagram-demo/b"`, `import (
	_ "example.com/diagram-demo/b"
	_ "fmt"
)`, 1))
	if plan := diagramUpdatePlan(t, repo); len(plan.Diagrams) != 0 {
		t.Fatalf("external import affected diagrams: %+v", plan.Diagrams)
	}
	repo.mustRun("update")
	repo.write(diagramWiki+diagram.ImportsPath, "graph LR\n  custom --> fake\n")
	stdout, _, code := repo.run("verify", "--strict", "--json")
	if code != 1 || !strings.Contains(stdout, "diagram_mismatch") {
		t.Fatalf("strict verification code=%d, report=%s", code, stdout)
	}
	plan = diagramUpdatePlan(t, repo)
	if got := diagramPlanPaths(plan); !reflect.DeepEqual(got, []string{diagram.ImportsPath}) || len(plan.Pages) != 0 {
		t.Fatalf("artifact-only repair planned pages=%v diagrams=%v", plan.Pages, got)
	}
	repo.mustRun("update")
	if got := repo.read(diagramWiki + diagram.ImportsPath); got != graph {
		t.Fatalf("repaired graph = %q, want original indexed bytes", got)
	}
	repo.mustRun("verify", "--strict")
}

func TestE2EDiagramTransitionsProtectUnmanagedFilesAndRecover(t *testing.T) {
	repo := moduleRepo(t, true)
	const configPath = ".agentwiki/config.yaml"
	const handDrawn = "graph LR\n  note --> custom\n"
	const notes = diagramWiki + "diagrams/modules/notes.mmd"
	repo.write(notes, handDrawn)
	// Lose dependency metadata before the first update, so recovery has only
	// the previous persisted index and the deterministic outputs for ownership.
	if err := os.Remove(filepath.Join(repo.root, ".agentwiki", update.DependenciesFileName)); err != nil {
		t.Fatal(err)
	}
	repo.write("c/c.go", strings.Replace(moduleA, "package a", "package c", 1))
	repo.mustRun("update")
	repo.mustRun("verify", "--strict")
	if got := repo.read(diagramWiki + diagram.ModulePath("c")); !strings.Contains(got, `m_c["c"]`) {
		t.Fatalf("new module diagram in recovery = %q", got)
	}

	cfg := repo.read(configPath)
	repo.write(configPath, strings.Replace(cfg, "  enabled: true", "  enabled: false", 1))
	plan := diagramUpdatePlan(t, repo)
	if got := diagramPlanPaths(plan); len(got) != 4 || len(plan.Diagrams[0].Reasons) != 1 || plan.Diagrams[0].Reasons[0].Code != "diagram_config_changed" {
		t.Fatalf("disabling diagrams planned %+v", plan.Diagrams)
	}
	generated := repo.read(diagramWiki + diagram.ImportsPath)
	repo.write(diagramWiki+diagram.ImportsPath, handDrawn)
	if _, stderr, code := repo.run("update"); code != 1 || !strings.Contains(stderr, "has local edits") || repo.read(diagramWiki+diagram.ImportsPath) != handDrawn {
		t.Fatalf("retiring an edited diagram code=%d, stderr=%q", code, stderr)
	}
	repo.write(diagramWiki+diagram.ImportsPath, generated)
	repo.mustRun("update")
	for _, name := range []string{diagram.ImportsPath, diagram.ModulePath("a"), diagram.ModulePath("b"), diagram.ModulePath("c")} {
		if _, err := os.Stat(filepath.Join(repo.root, diagramWiki, filepath.FromSlash(name))); !os.IsNotExist(err) {
			t.Fatalf("disabled diagram %s still exists: %v", name, err)
		}
	}
	if strings.Contains(repo.read(diagramWiki+"index.md"), diagram.Section) || repo.read(notes) != handDrawn {
		t.Fatal("disabled diagrams left an embed or changed a handwritten sidecar")
	}
	repo.mustRun("verify", "--strict")
	if !diagramUpdatePlan(t, repo).AlreadyCurrent {
		t.Fatal("repeat update after disabling diagrams was not empty")
	}

	repo.write(diagramWiki+diagram.ImportsPath, handDrawn)
	repo.write(configPath, cfg)
	for _, args := range [][]string{{"generate", "--no-scan"}, {"update"}} {
		baseDir := filepath.Join(repo.root, ".agentwiki")
		before := snapshotTree(t, baseDir)
		_, stderr, code := repo.run(args...)
		if code != 1 || !strings.Contains(stderr, "unmanaged diagram") || !strings.Contains(stderr, diagram.ImportsPath) {
			t.Fatalf("%v code=%d, stderr=%q, want named diagram conflict", args, code, stderr)
		}
		if after := snapshotTree(t, baseDir); !treeEqual(before, after) {
			t.Fatalf("%v altered artifacts on a diagram conflict", args)
		}
	}
}

func TestE2EDiagramWritesRefuseFilesystemAliases(t *testing.T) {
	for _, command := range []string{"generate", "update"} {
		for _, test := range []struct {
			alias, canonical string
		}{
			{alias: "diagrams/Imports.mmd", canonical: diagram.ImportsPath},
			{alias: "Diagrams/imports.mmd", canonical: diagram.ImportsPath},
			{alias: "diagrams/Modules/a.mmd", canonical: diagram.ModulePath("a")},
			{alias: "diagrams/modules/A.MMD", canonical: diagram.ModulePath("a")},
		} {
			t.Run(command+"/"+test.alias, func(t *testing.T) {
				repo := newE2ERepo(t)
				repo.write(".gitignore", ".agentwiki/\n")
				repo.write("a/a.go", moduleA)
				repo.commit("diagram alias fixture")
				repo.mustRun("init")
				if command == "update" {
					const settings = ".agentwiki/config.yaml"
					enabled := repo.read(settings)
					repo.write(settings, strings.Replace(enabled, "  enabled: true", "  enabled: false", 1))
					repo.mustRun("generate", "--harness", "none")
					repo.write(settings, enabled)
				}
				repo.write(diagramWiki+test.alias, "graph LR\n  handwritten --> preserved\n")
				if _, err := os.Lstat(filepath.Join(repo.root, diagramWiki, filepath.FromSlash(test.canonical))); os.IsNotExist(err) {
					t.Skip("this filesystem distinguishes the two spellings")
				} else if err != nil {
					t.Fatal(err)
				}
				baseDir := filepath.Join(repo.root, ".agentwiki")
				before := snapshotTree(t, baseDir)
				args := []string{command}
				if command == "generate" {
					args = append(args, "--harness", "none")
				}
				_, stderr, code := repo.run(args...)
				if code != 1 || !strings.Contains(stderr, "alias") || !strings.Contains(stderr, test.canonical) {
					t.Errorf("%v code=%d stderr=%q, want named diagram alias error", args, code, stderr)
				}
				if after := snapshotTree(t, baseDir); !treeEqual(before, after) {
					t.Error("diagram alias conflict mutated AgentWiki artifacts")
				}
			})
		}
	}
}

func diagramUpdatePlan(t *testing.T, repo *e2eRepo) update.Plan {
	t.Helper()
	stdout, _ := repo.mustRun("update", "--plan", "--json")
	var plan update.Plan
	if err := json.Unmarshal([]byte(stdout), &plan); err != nil {
		t.Fatal(err)
	}
	return plan
}

func diagramPlanPaths(plan update.Plan) []string {
	var result []string
	for _, item := range plan.Diagrams {
		result = append(result, item.Page)
	}
	return result
}
