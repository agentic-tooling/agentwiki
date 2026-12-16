package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/agentic-tooling/agentwiki/internal/diagram"
)

const rendererConfigPath = ".agentwiki/config.yaml"

func TestE2EReadmeImagesDoNotBreakGeneration(t *testing.T) {
	repo := newE2ERepo(t)
	repo.write("README.md", "# Fixture\n\n![CI](https://example.invalid/build.svg) [![Status](https://example.invalid/status.svg)](https://example.invalid/status) <img src=\"assets/badge.png\">\nDocumented behavior.\n")
	repo.mustRun("init")
	repo.mustRun("generate", "--no-render")
	for _, page := range []string{"index.md", "quickstart.md"} {
		content := repo.read(diagramWiki + page)
		if !strings.Contains(content, "Documented behavior.") || strings.Contains(content, "example.invalid") || strings.Contains(content, "badge.png") {
			t.Fatalf("%s did not retain only README prose: %s", page, content)
		}
	}
	repo.mustRun("verify", "--strict")
}

func TestE2EFirstDiagramGenerationPreservesExistingAssetsAndRefusesConflicts(t *testing.T) {
	repo := newE2ERepo(t)
	repo.write("a/a.go", moduleA)
	repo.mustRun("init")
	renderer, calls := fakeDiagramRenderer(t)
	diagramRendererConfig(repo, renderer, "svg")
	t.Setenv("AGENTWIKI_ALLOWED_RENDERER", renderer)
	const asset = diagramWiki + "assets/logo.svg"
	const conflict = diagramWiki + "index.md"
	repo.write(asset, "existing logo")
	repo.write(conflict, "# Existing index\n")
	assertRendererFailureUnchanged(t, repo, "unmanaged wiki page index.md", "generate")
	assertRendererCalls(t, calls)
	if err := os.Remove(filepath.Join(repo.root, conflict)); err != nil {
		t.Fatal(err)
	}
	repo.mustRun("generate")
	repo.mustRun("verify", "--strict")
	assertRendererCalls(t, calls, "imports.svg", "a.svg")
	if repo.read(asset) != "existing logo" {
		t.Fatal("generation changed the existing wiki asset")
	}
}

func TestE2EDiagramRendererCachesBySourceAndRepairsDrift(t *testing.T) {
	repo := moduleRepo(t, true)
	renderer, calls := fakeDiagramRenderer(t)
	diagramRendererConfig(repo, renderer, "svg")
	t.Setenv("AGENTWIKI_ALLOWED_RENDERER", renderer)

	repo.mustRun("generate", "--harness", "none")
	assertRendererCalls(t, calls, "imports.svg", "a.svg", "b.svg")
	if body := repo.read(diagramWiki + "index.md"); !strings.Contains(body, "![Dependency diagram](diagrams/imports.svg)") || !strings.Contains(body, "<details>\n<summary>Mermaid source</summary>") {
		t.Fatalf("index missing rendered diagram or details: %s", body)
	}
	if page := repo.read(diagramWiki + "modules/a.md"); strings.Contains(page, ".svg)") {
		t.Fatal("isolated module gained an image embed")
	}
	repo.mustRun("verify", "--strict")
	repo.mustRun("generate", "--harness", "none")
	if !diagramUpdatePlan(t, repo).AlreadyCurrent {
		t.Fatal("rendered artifacts left a pending update")
	}
	assertRendererCalls(t, calls, "imports.svg", "a.svg", "b.svg")

	const image = diagramWiki + "diagrams/modules/a.svg"
	repo.write(image, "edited cached image")
	repo.mustRun("update")
	assertRendererCalls(t, calls, "imports.svg", "a.svg", "b.svg", "a.svg")
	if !strings.HasPrefix(repo.read(image), "fixture image\n") {
		t.Fatal("cached image drift was not repaired")
	}
	if err := os.Remove(filepath.Join(repo.root, image)); err != nil {
		t.Fatal(err)
	}
	repo.mustRun("update")
	assertRendererCalls(t, calls, "imports.svg", "a.svg", "b.svg", "a.svg", "a.svg")

	repo.write("go.mod", "module example.com/diagram-fixture\n")
	repo.write("a/a.go", strings.Replace(moduleA, "package a\n", "package a\n\nimport _ \"example.com/diagram-fixture/b\"\n", 1))
	repo.mustRun("update")
	assertRendererCalls(t, calls, "imports.svg", "a.svg", "b.svg", "a.svg", "a.svg", "imports.svg", "a.svg", "b.svg")
	if body := repo.read(diagramWiki + "modules/a.md"); !strings.Contains(body, "![Dependency diagram](../diagrams/modules/a.svg)") {
		t.Fatalf("module missing relative image: %s", body)
	}
	repo.mustRun("verify", "--strict")

	t.Setenv("AGENTWIKI_ALLOWED_RENDERER", "")
	repo.mustRun("generate", "--no-render")
	if body := repo.read(diagramWiki + "modules/a.md"); strings.Contains(body, ".svg)") || !strings.Contains(body, "```mermaid\n") {
		t.Fatalf("no-render did not restore the fenced embed: %s", body)
	}
	repo.mustRun("verify", "--strict")
	repo.mustRun("update")
	assertRendererCalls(t, calls, "imports.svg", "a.svg", "b.svg", "a.svg", "a.svg", "imports.svg", "a.svg", "b.svg")

	diagramRendererConfig(repo, renderer, "png")
	repo.mustRun("update", "--allow-renderer", renderer)
	assertRendererCalls(t, calls, "imports.svg", "a.svg", "b.svg", "a.svg", "a.svg", "imports.svg", "a.svg", "b.svg", "imports.png", "a.png", "b.png")
	if _, err := os.Stat(filepath.Join(repo.root, image)); !os.IsNotExist(err) {
		t.Fatalf("obsolete image still occupies %s: %v", image, err)
	}
	repo.mustRun("verify", "--strict")
	if err := os.Remove(filepath.Join(repo.root, diagramWiki, diagram.ImagePath(diagram.ImportsPath, "png"))); err != nil {
		t.Fatal(err)
	}
	if stdout, _, code := repo.run("verify", "--strict", "--json"); code != 1 || !strings.Contains(stdout, "image_missing") {
		t.Fatalf("strict verification code=%d, report=%s, want a missing image", code, stdout)
	}
}

func TestE2EDiagramRendererRejectsUnapprovedCheckoutCommandAndUnmanagedImage(t *testing.T) {
	repo := moduleRepo(t, false)
	renderer, calls := fakeDiagramRenderer(t)
	t.Setenv("AGENTWIKI_ALLOWED_RENDERER", "")
	diagramRendererConfig(repo, renderer, "svg")
	assertRendererFailureUnchanged(t, repo, "requires approval", "generate")
	assertRendererFailureUnchanged(t, repo, "requires approval", "update")
	assertRendererCalls(t, calls)

	checkoutExecutable := filepath.Join(repo.root, "checkout-renderer")
	executable := strings.SplitN(renderer, "' ", 2)[0][1:]
	data, err := os.ReadFile(executable)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(checkoutExecutable, data, 0o700); err != nil {
		t.Fatal(err)
	}
	untrusted := strings.Replace(renderer, executable, checkoutExecutable, 1)
	diagramRendererConfig(repo, untrusted, "svg")
	assertRendererFailureUnchanged(t, repo, "outside the checkout", "generate", "--allow-renderer", untrusted)
	assertRendererCalls(t, calls)

	diagramRendererConfig(repo, renderer, "svg")
	t.Setenv("AGENTWIKI_ALLOWED_RENDERER", renderer)
	const canonical = diagramWiki + "diagrams/imports.svg"
	repo.write(canonical, "handwritten")
	for _, command := range []string{"generate", "update"} {
		assertRendererFailureUnchanged(t, repo, "unmanaged diagram image", command)
	}
	if err := os.Remove(filepath.Join(repo.root, canonical)); err != nil {
		t.Fatal(err)
	}
	const alias = diagramWiki + "diagrams/Imports.svg"
	repo.write(alias, "handwritten")
	if _, err := os.Lstat(filepath.Join(repo.root, canonical)); os.IsNotExist(err) {
		t.Skip("this filesystem distinguishes the two spellings")
	} else if err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"generate", "update"} {
		assertRendererFailureUnchanged(t, repo, "filesystem alias", command)
	}
	if repo.read(alias) != "handwritten" {
		t.Fatal("renderer changed an unmanaged aliased file")
	}
	assertRendererCalls(t, calls)
	if err := os.Remove(filepath.Join(repo.root, alias)); err != nil {
		t.Fatal(err)
	}
	repo.mustRun("generate")
	before := repo.read(canonical)
	if err := os.Rename(filepath.Join(repo.root, canonical), filepath.Join(repo.root, alias)); err != nil {
		t.Fatal(err)
	}
	assertRendererFailureUnchanged(t, repo, "filesystem alias", "update")
	if repo.read(alias) != before {
		t.Fatal("update changed a managed aliased file")
	}
}

func TestE2EDiagramRendererFailureKeepsWikiAndIndex(t *testing.T) {
	for _, command := range []string{"generate", "update"} {
		for _, mode := range []string{"exit", "missing", "symlink"} {
			t.Run(command+"/"+mode, func(t *testing.T) {
				repo := moduleRepo(t, false)
				renderer, calls := fakeDiagramRenderer(t)
				diagramRendererConfig(repo, renderer, "svg")
				t.Setenv("AGENTWIKI_ALLOWED_RENDERER", renderer)
				t.Setenv("FAKE_DIAGRAM_MODE", mode)
				repo.write("b/b.go", moduleB)
				want := "did not write a nonempty regular output"
				if mode == "exit" {
					want = "renderer failed (exit 9)"
				}
				assertRendererFailureUnchanged(t, repo, want, command)
				assertRendererCalls(t, calls, "imports.svg", "a.svg")
			})
		}
	}
}

func fakeDiagramRenderer(t *testing.T) (template, calls string) {
	t.Helper()
	dir := t.TempDir()
	script := filepath.Join(dir, "fixture renderer")
	calls = filepath.Join(dir, "calls")
	if err := os.WriteFile(script, []byte(`#!/bin/sh
set -eu
input="${1#--input=}"
output="$2"
test "$3" = 'one argument'
test "$4" = '$(false)'
test "$5" = ';'
test -f "$input"
name="${output##*/}"
printf '%s\n' "$name" >> "$FAKE_DIAGRAM_CALLS"
if [ "$name" != "imports.svg" ]; then
  case "${FAKE_DIAGRAM_MODE-}" in
    exit) printf 'partial' > "$output"; exit 9 ;;
    missing) exit 0 ;;
    symlink) ln -s "$input" "$output"; exit 0 ;;
  esac
fi
printf 'fixture image\n' > "$output"
cat "$input" >> "$output"
`), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_DIAGRAM_CALLS", calls)
	t.Setenv("FAKE_DIAGRAM_MODE", "")
	return "'" + script + "' --input=\"{input}\" {output} 'one argument' '$(false)' ;", calls
}

func diagramRendererConfig(repo *e2eRepo, renderer, format string) {
	repo.t.Helper()
	cfg := repo.read(rendererConfigPath)
	prefix, _, found := strings.Cut(cfg, "\ndiagrams:\n")
	if !found {
		repo.t.Fatal("fixture configuration is missing the diagrams block")
	}
	repo.write(rendererConfigPath, prefix+"\ndiagrams:\n  enabled: true\n  renderer: "+strconv.Quote(renderer)+"\n  format: "+format+"\n")
}

func assertRendererCalls(t *testing.T, file string, want ...string) {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	got := strings.Fields(string(data))
	if !slices.Equal(got, want) {
		t.Fatalf("renderer called for %v, want %v", got, want)
	}
}

func assertRendererFailureUnchanged(t *testing.T, repo *e2eRepo, want string, args ...string) {
	t.Helper()
	base := filepath.Join(repo.root, ".agentwiki")
	before := snapshotTree(t, base)
	_, stderr, code := repo.run(args...)
	if code != 1 || !strings.Contains(stderr, want) {
		t.Fatalf("Run(%v) code %d, stderr=%q, want %q", args, code, stderr, want)
	}
	if after := snapshotTree(t, base); !treeEqual(before, after) {
		t.Fatalf("Run(%v) changed wiki or index on renderer failure", args)
	}
}
