package wiki

import (
	"context"
	"flag"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/diagram"
	"github.com/agentic-tooling/agentwiki/internal/index"
	"github.com/agentic-tooling/agentwiki/internal/scanner"
	"github.com/agentic-tooling/agentwiki/internal/update"
	"github.com/agentic-tooling/agentwiki/internal/verify"
)

// goldenVersion keeps the index.md footer stable across builds.
const goldenVersion = "0.0.0-test"

var updateGolden = flag.Bool("update", false, "rewrite the golden wiki fixtures under testdata/golden")

func TestGenerateNoneMatchesGoldenWiki(t *testing.T) {
	for _, fixture := range []string{"gorepo", "tsrepo"} {
		t.Run(fixture, func(t *testing.T) {
			root, cfg := goldenFixture(t, fixture)
			if _, err := GenerateNone(context.Background(), GenerateOptions{Root: root, Config: cfg, Version: goldenVersion}); err != nil {
				t.Fatal(err)
			}
			report, err := verify.Run(verify.Options{Root: root, Config: cfg})
			if err != nil {
				t.Fatal(err)
			}
			if !report.OK {
				t.Fatalf("verify errors = %#v", report.Errors)
			}
			compareGolden(t, fixture, readWiki(t, filepath.Join(root, cfg.WikiDir, "wiki")))
		})
	}
}

func TestGenerateNoneIsByteIdenticalOnRepeatedRuns(t *testing.T) {
	root, cfg := goldenFixture(t, "gorepo")
	opts := GenerateOptions{Root: root, Config: cfg, Version: goldenVersion}
	if _, err := GenerateNone(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	first := readWiki(t, filepath.Join(root, cfg.WikiDir, "wiki"))
	if _, err := GenerateNone(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	if second := readWiki(t, filepath.Join(root, cfg.WikiDir, "wiki")); !reflect.DeepEqual(first, second) {
		t.Fatalf("second generate produced different bytes\nfirst=%v\nsecond=%v", pageNames(first), pageNames(second))
	}
}

func TestUpdatePlanTouchesOnlyTheChangedModulePage(t *testing.T) {
	root, cfg := goldenFixture(t, "tsrepo")
	if _, err := GenerateNone(context.Background(), GenerateOptions{Root: root, Config: cfg, Version: goldenVersion}); err != nil {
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
	appended := "\nexport function pad(value: string): string {\n  return ` ${value} `;\n}\n"
	changed := filepath.Join(root, "src", "lib", "text.ts")
	content, err := os.ReadFile(changed)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(changed, append(content, []byte(appended)...), 0o644); err != nil {
		t.Fatal(err)
	}
	current, err := scanner.Collect(context.Background(), scanner.Options{Root: root, Config: cfg})
	if err != nil {
		t.Fatal(err)
	}

	outputs := make(map[string]string, len(dependencies.Pages))
	for _, dependency := range dependencies.Pages {
		page, err := os.ReadFile(filepath.Join(baseDir, "wiki", filepath.FromSlash(dependency.Page)))
		if err != nil {
			t.Fatal(err)
		}
		outputs[dependency.Page] = update.HashBytes(page)
	}
	plan, err := update.BuildPlan(update.PlanOptions{
		Previous: previous, Current: current, Dependencies: dependencies.Pages,
		CurrentGenerators: GeneratorVersions([]index.Snapshot{previous.Snapshot(), current}, cfg), ModuleOptions: ModuleOptions(cfg),
		CurrentPageOutputs: outputs,
	})
	if err != nil {
		t.Fatal(err)
	}

	var planned, modulePages []string
	reasons := map[string][]string{}
	for _, page := range plan.Pages {
		planned = append(planned, page.Page)
		if strings.HasPrefix(page.Page, "modules/") {
			modulePages = append(modulePages, page.Page)
		}
		for _, reason := range page.Reasons {
			reasons[page.Page] = append(reasons[page.Page], reason.Code)
		}
	}
	if want := []string{"modules/src-lib.md"}; !reflect.DeepEqual(modulePages, want) {
		t.Fatalf("planned module pages = %v, want %v (all planned: %v)", modulePages, want, planned)
	}
	if !containsString(planned, IndexPage) {
		t.Fatalf("planned pages = %v, want index.md", planned)
	}
	if !containsString(reasons["modules/src-lib.md"], "module_files_changed") {
		t.Fatalf("module reasons = %v, want module_files_changed", reasons["modules/src-lib.md"])
	}
}

func TestUpdatePlanReportsMembershipAndImportEdgeChanges(t *testing.T) {
	root, cfg := goldenFixture(t, "tsrepo")
	if _, err := GenerateNone(context.Background(), GenerateOptions{Root: root, Config: cfg, Version: goldenVersion}); err != nil {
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
	// A new file in src/lib both grows that module's file set and drops the
	// import edge from src, because index.ts stops importing text.ts.
	if err := os.WriteFile(filepath.Join(root, "src", "lib", "extra.ts"), []byte("export const extra = 1;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "src", "index.ts"), []byte("export const summarize = (input: string) => input;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	current, err := scanner.Collect(context.Background(), scanner.Options{Root: root, Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := update.BuildPlan(update.PlanOptions{
		Previous: previous, Current: current, Dependencies: dependencies.Pages,
		CurrentGenerators: GeneratorVersions([]index.Snapshot{previous.Snapshot(), current}, cfg), ModuleOptions: ModuleOptions(cfg),
	})
	if err != nil {
		t.Fatal(err)
	}
	codes := map[string]bool{}
	for _, page := range plan.Pages {
		for _, reason := range page.Reasons {
			codes[reason.Code] = true
		}
	}
	for _, want := range []string{"module_membership_changed", "import_edges_changed"} {
		if !codes[want] {
			t.Fatalf("plan reason codes = %v, want %s", codes, want)
		}
	}
}

// goldenFixture copies a committed fixture repo into a temp dir and scans it.
func goldenFixture(t *testing.T, name string) (string, config.Config) {
	t.Helper()
	root := t.TempDir()
	source := filepath.Join("testdata", name)
	err := filepath.WalkDir(source, func(file string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(source, file)
		if err != nil {
			return err
		}
		target := filepath.Join(root, rel)
		if entry.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		content, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		return os.WriteFile(target, content, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	// The fixtures are small, so a lower symbol floor is what makes more than
	// one directory qualify.
	cfg.Modules.MinSymbols = 2
	if _, err := scanner.Run(context.Background(), scanner.Options{Root: root, Config: cfg}); err != nil {
		t.Fatal(err)
	}
	return root, cfg
}

func readWiki(t *testing.T, wikiDir string) map[string]string {
	t.Helper()
	pages := map[string]string{}
	err := filepath.WalkDir(wikiDir, func(file string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || (filepath.Ext(entry.Name()) != ".md" && filepath.Ext(entry.Name()) != ".mmd") {
			return nil
		}
		rel, err := filepath.Rel(wikiDir, file)
		if err != nil {
			return err
		}
		content, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		pages[filepath.ToSlash(rel)] = string(content)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return pages
}

// compareGolden diffs the generated module pages against committed goldens, or
// rewrites them under -update.
func compareGolden(t *testing.T, fixture string, pages map[string]string) {
	t.Helper()
	goldenDir := filepath.Join("testdata", "golden", fixture)
	wanted := map[string]string{}
	for page, content := range pages {
		if page != IndexPage && !strings.HasPrefix(page, "modules/") && !diagram.IsPath(page) {
			continue
		}
		wanted[page] = content
	}
	if *updateGolden {
		if err := os.RemoveAll(goldenDir); err != nil {
			t.Fatal(err)
		}
		for page, content := range wanted {
			file := filepath.Join(goldenDir, filepath.FromSlash(page))
			if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		t.Logf("rewrote %d golden pages under %s", len(wanted), goldenDir)
		return
	}
	golden := readWiki(t, goldenDir)
	if !reflect.DeepEqual(pageNames(golden), pageNames(wanted)) {
		t.Fatalf("golden pages = %v, generated = %v; rerun with -update", pageNames(golden), pageNames(wanted))
	}
	for page, content := range wanted {
		if golden[page] != content {
			t.Fatalf("%s does not match its golden file; rerun with -update\n--- golden ---\n%s\n--- generated ---\n%s", page, golden[page], content)
		}
	}
}

func pageNames(pages map[string]string) []string {
	names := make([]string, 0, len(pages))
	for name := range pages {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func TestApplyUpdateDeletesModulePagesThatStoppedQualifying(t *testing.T) {
	root, cfg := goldenFixture(t, "tsrepo")
	generate := GenerateOptions{Root: root, Config: cfg, Version: goldenVersion}
	if _, err := GenerateNone(context.Background(), generate); err != nil {
		t.Fatal(err)
	}
	baseDir := filepath.Join(root, cfg.WikiDir)
	orphan := filepath.Join(baseDir, "wiki", "modules", "src-lib.md")
	if _, err := os.Stat(orphan); err != nil {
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
	if err := os.RemoveAll(filepath.Join(root, "src", "lib")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "src", "index.ts"), []byte("export const a = 1;\nexport const b = 2;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	current, err := scanner.Collect(context.Background(), scanner.Options{Root: root, Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	outputs := make(map[string]string, len(dependencies.Pages))
	for _, dependency := range dependencies.Pages {
		page, err := os.ReadFile(filepath.Join(baseDir, "wiki", filepath.FromSlash(dependency.Page)))
		if err != nil {
			t.Fatal(err)
		}
		outputs[dependency.Page] = update.HashBytes(page)
	}
	plan, err := update.BuildPlan(update.PlanOptions{
		Previous: previous, Current: current, Dependencies: dependencies.Pages,
		CurrentGenerators: GeneratorVersions([]index.Snapshot{previous.Snapshot(), current}, cfg), ModuleOptions: ModuleOptions(cfg),
		CurrentPageOutputs: outputs,
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := ApplyUpdate(context.Background(), UpdateOptions{
		Root: root, Config: cfg, Current: current, Plan: plan, Dependencies: dependencies,
		DependencyValid: true, Version: goldenVersion,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(result.RemovedPages, []string{"modules/src-lib.md"}) {
		t.Fatalf("removed pages = %v, want the orphaned module page", result.RemovedPages)
	}
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Fatalf("orphan stat err = %v, want not exist", err)
	}
	state, err := update.LoadDependencies(baseDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, dependency := range state.Pages {
		if dependency.Page == "modules/src-lib.md" {
			t.Fatal("dependency state still tracks the removed module page")
		}
	}
	report, err := verify.Run(verify.Options{Root: root, Config: cfg})
	if err != nil || !report.OK {
		t.Fatalf("verify report = %#v, err = %v", report.Errors, err)
	}
}

// A directory that only qualifies in the current snapshot must still be
// planned, or index.md links a page update never writes and verify rejects.
func TestUpdateGeneratesAPageForANewlyQualifyingDirectory(t *testing.T) {
	root, cfg := goldenFixture(t, "tsrepo")
	if _, err := GenerateNone(context.Background(), GenerateOptions{Root: root, Config: cfg, Version: goldenVersion}); err != nil {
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
	if err := os.MkdirAll(filepath.Join(root, "src", "net"), 0o755); err != nil {
		t.Fatal(err)
	}
	source := "export function get(url: string): string {\n  return url;\n}\n\nexport function post(url: string): string {\n  return url;\n}\n"
	if err := os.WriteFile(filepath.Join(root, "src", "net", "client.ts"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	current, err := scanner.Collect(context.Background(), scanner.Options{Root: root, Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	outputs := make(map[string]string, len(dependencies.Pages))
	for _, dependency := range dependencies.Pages {
		page, err := os.ReadFile(filepath.Join(baseDir, "wiki", filepath.FromSlash(dependency.Page)))
		if err != nil {
			t.Fatal(err)
		}
		outputs[dependency.Page] = update.HashBytes(page)
	}
	plan, err := update.BuildPlan(update.PlanOptions{
		Previous: previous, Current: current, Dependencies: dependencies.Pages,
		CurrentGenerators:  GeneratorVersions([]index.Snapshot{previous.Snapshot(), current}, cfg),
		ModuleOptions:      ModuleOptions(cfg),
		CurrentPageOutputs: outputs,
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := ApplyUpdate(context.Background(), UpdateOptions{
		Root: root, Config: cfg, Current: current, Plan: plan, Dependencies: dependencies,
		DependencyValid: true, Version: goldenVersion,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !containsString(result.ChangedPages, "modules/src-net.md") {
		t.Fatalf("changed pages = %v, want the new module page", result.ChangedPages)
	}
	if _, err := os.Stat(filepath.Join(baseDir, "wiki", "modules", "src-net.md")); err != nil {
		t.Fatal(err)
	}
	report, err := verify.Run(verify.Options{Root: root, Config: cfg})
	if err != nil || !report.OK {
		t.Fatalf("verify report = %#v, err = %v", report.Errors, err)
	}
}
