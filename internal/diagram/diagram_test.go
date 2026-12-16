package diagram

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/index"
	"github.com/agentic-tooling/agentwiki/internal/modules"
)

func TestBuildBoundsRepoDiagramsDeterministically(t *testing.T) {
	var dirs []string
	var imports []index.ImportRecord
	for group := range 20 {
		for unit := range 10 {
			dir := fmt.Sprintf("group-%02d/unit-%02d", group, unit)
			target := fmt.Sprintf("group-%02d/unit-%02d", (group+1)%20, unit)
			dirs = append(dirs, dir)
			imports = append(imports, index.ImportRecord{File: dir + "/x.ts", Target: target})
		}
	}
	selection := fixtureModules(dirs)
	settings := config.Diagrams{Enabled: true, MaxNodes: 10}
	set := Build(selection, imports, settings)
	actual := set[ImportsPath].Text
	if nodes := strings.Count(actual, "[\""); nodes != settings.MaxNodes || !strings.Contains(actual, "Grouped 200 modules into 20 top-level directories") ||
		!strings.Contains(actual, "omitted_modules[\"other\"]") || !strings.Contains(actual, "grouping 11 into other") {
		t.Fatalf("bounded repo graph has %d nodes:\n%s", nodes, actual)
	}
	slices.Reverse(dirs)
	slices.Reverse(imports)
	if repeated := Build(fixtureModules(dirs), imports, settings); !reflect.DeepEqual(set, repeated) {
		t.Fatal("diagram output depends on input ordering")
	}
	if topOnly := Build(selection, imports, config.Diagrams{Enabled: true, MaxNodes: 30})[ImportsPath].Text; strings.Count(topOnly, "[\"") != 20 || strings.Contains(topOnly, "omitted_modules") {
		t.Fatalf("expected top-level collapse only:\n%s", topOnly)
	}
}

func TestBuildNeighborhoodKeepsDependenciesBeforeDependents(t *testing.T) {
	selection := fixtureModules([]string{"subject", "dependency-a", "dependency-b", "dependent", "isolated"})
	imports := []index.ImportRecord{
		{File: "subject/x.ts", Target: "dependency-b"},
		{File: "subject/x.ts", Target: "dependency-a"},
		{File: "subject/x.ts", Target: "dependency-a"},
		{File: "dependent/x.ts", Target: "subject"},
		{File: "dependency-a/x.ts", Target: "dependency-b"},
		{File: "subject/x.ts", Target: "external-package"},
	}
	set := Build(selection, imports, config.Diagrams{Enabled: true, MaxNodes: 3})
	module := set[ModulePath("subject")]
	if !module.Embed || strings.Count(module.Text, "[\"") != 3 || strings.Count(module.Text, "m_subject --> m_dependency-a") != 1 ||
		!strings.Contains(module.Text, "omitted_modules[\"and 2 more\"]") || !strings.Contains(module.Text, "class m_subject subject") ||
		strings.Contains(module.Text, "m_dependent[") || strings.Contains(module.Text, "m_dependency-a -->") || strings.Contains(module.Text, "external-package") {
		t.Fatalf("unexpected one-hop diagram:\n%s", module.Text)
	}
	if isolated := set[ModulePath("isolated")]; isolated.Embed || !strings.Contains(isolated.Text, "m_isolated") {
		t.Fatalf("isolated module should have a sidecar without a page embed: %+v", isolated)
	}
	if single := Build(selection, imports, config.Diagrams{Enabled: true, MaxNodes: 1})[ModulePath("subject")].Text; strings.Count(single, "[\"") != 1 ||
		!strings.Contains(single, "Omitted 3 neighbors") {
		t.Fatalf("single-node cap lost the subject or its omission note:\n%s", single)
	}
}

func TestBuildEscapesMermaidLabelsAndReservesNodeIDs(t *testing.T) {
	const odd = "end/odd \"[x]`<tag> & more"
	selection := fixtureModules([]string{"end", "123", odd})
	imports := []index.ImportRecord{{File: odd + "/x.ts", Target: "end"}, {File: "end/x.ts", Target: "123"}}
	styled := Build(selection, imports, config.Diagrams{Enabled: true, MaxNodes: 30})[ImportsPath].Text
	if strings.Contains(styled, "<tag>") || strings.Contains(styled, "`") || !strings.Contains(styled, "#34;#91;x#93;#96;#60;tag#62;") ||
		!strings.Contains(styled, "m_end --> m_123") {
		t.Fatalf("unsafe or ambiguous Mermaid syntax:\n%s", styled)
	}
	if disabled := Build(selection, imports, config.Diagrams{Enabled: false, MaxNodes: 30}); len(disabled) != 0 {
		t.Fatalf("disabled diagrams = %v", disabled.Paths())
	}
}

func fixtureModules(dirs []string) modules.Selection {
	var snapshot index.Snapshot
	for _, dir := range dirs {
		file := dir + "/x.ts"
		snapshot.Files = append(snapshot.Files, index.FileRecord{Path: file, Kind: index.FileKindSource})
		snapshot.Symbols = append(snapshot.Symbols, index.SymbolRecord{File: file, Name: "visible"})
	}
	return modules.Select(snapshot, modules.Options{MinSymbols: 1, MaxDepth: 3, MaxPages: len(dirs)})
}
