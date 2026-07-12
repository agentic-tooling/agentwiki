package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/agentic-tooling/personalwiki/internal/agentfiles"
	"github.com/agentic-tooling/personalwiki/internal/config"
	"github.com/agentic-tooling/personalwiki/internal/harness"
	"github.com/agentic-tooling/personalwiki/internal/index"
	"github.com/agentic-tooling/personalwiki/internal/repo"
	"github.com/agentic-tooling/personalwiki/internal/scanner"
	"github.com/agentic-tooling/personalwiki/internal/update"
	"github.com/agentic-tooling/personalwiki/internal/verify"
	"github.com/agentic-tooling/personalwiki/internal/wiki"
)

const usage = `personalwiki init      [--wiki-dir DIR] [--harness NAME] [--no-agent-files] [--force]
personalwiki scan      [--json] [--changed-only] [--language LANG]
personalwiki generate  [--harness claude|codex|opencode|none] [--dry-run] [--no-scan]
personalwiki verify    [--strict] [--json]
personalwiki agents install [--target claude|codex|opencode|all] [--scope project] [--force]
personalwiki update --plan [--json]
`

const configLocationFile = ".personalwiki/location"

// Run executes the CLI and returns a process exit code.
func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}

	switch args[0] {
	case "init":
		return runInit(ctx, args[1:], stdout, stderr)
	case "scan":
		return runScan(ctx, args[1:], stdout, stderr)
	case "generate":
		return runGenerate(ctx, args[1:], stdout, stderr)
	case "verify":
		return runVerify(args[1:], stdout, stderr)
	case "agents":
		return runAgents(ctx, args[1:], stdout, stderr)
	case "update":
		return runUpdate(ctx, args[1:], stdout, stderr)
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	default:
		fmt.Fprintf(stderr, "unknown command %q\n\n%s", args[0], usage)
		return 2
	}
}

func runUpdate(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	fs.SetOutput(stderr)
	planOnly := fs.Bool("plan", false, "show the read-only update plan")
	jsonOut := fs.Bool("json", false, "print machine-readable plan")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "update: unexpected positional arguments")
		return 2
	}
	if !*planOnly {
		fmt.Fprintln(stderr, "update: only --plan is implemented")
		return 2
	}
	root, err := repo.FindRootFrom(".", os.Getwd)
	if err != nil {
		fmt.Fprintf(stderr, "update --plan: %v\n", err)
		return 1
	}
	cfg, err := loadConfig(root)
	if err != nil {
		fmt.Fprintf(stderr, "update --plan: %v\n", err)
		return 1
	}
	baseDir := filepath.Join(root, filepath.FromSlash(cfg.WikiDir))
	previous, err := index.Load(baseDir)
	if err != nil {
		fmt.Fprintf(stderr, "update --plan: load persisted index: %v\n", err)
		return 1
	}
	current, err := scanner.Collect(ctx, scanner.Options{Root: root, Config: cfg})
	if err != nil {
		fmt.Fprintf(stderr, "update --plan: collect current index: %v\n", err)
		return 1
	}

	dependencies, dependencyErr := update.LoadDependencies(baseDir)
	planOptions := update.PlanOptions{
		Previous:          previous,
		Current:           current,
		CurrentGenerators: wiki.GeneratorVersions(),
		CurrentHarness:    cfg.Harness,
	}
	if dependencyErr == nil {
		planOptions.Dependencies = dependencies.Pages
	} else {
		planOptions.FallbackPages, err = existingGeneratedPages(baseDir, planOptions.CurrentGenerators)
		if err != nil {
			fmt.Fprintf(stderr, "update --plan: inspect generated pages: %v\n", err)
			return 1
		}
		if len(planOptions.FallbackPages) == 0 {
			fmt.Fprintf(stderr, "update --plan: load page dependencies: %v\n", dependencyErr)
			return 1
		}
		if os.IsNotExist(dependencyErr) {
			planOptions.FallbackReason = "missing_dependency_metadata"
		} else {
			planOptions.FallbackReason = "invalid_dependency_metadata"
		}
	}

	updatePlan, err := update.BuildPlan(planOptions)
	if err != nil {
		fmt.Fprintf(stderr, "update --plan: %v\n", err)
		return 1
	}
	if *jsonOut {
		encoder := json.NewEncoder(stdout)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(updatePlan); err != nil {
			fmt.Fprintf(stderr, "update --plan: encode JSON: %v\n", err)
			return 1
		}
		return 0
	}
	writePlan(stdout, updatePlan)
	return 0
}

func writePlan(stdout io.Writer, plan update.Plan) {
	if plan.AlreadyCurrent {
		fmt.Fprintf(stdout, "update plan: already current (%d changed inputs)\n", len(plan.Changes))
		return
	}
	fmt.Fprintf(stdout, "update plan: %d changed files, %d changed inputs, %d affected pages\n", len(plan.ChangedFiles), len(plan.Changes), len(plan.Pages))
	for _, page := range plan.Pages {
		fmt.Fprintf(stdout, "\n%s\n", page.Page)
		for _, reason := range page.Reasons {
			fmt.Fprintf(stdout, "  - %s: %s\n", reason.Code, reason.Input)
		}
	}
}

func existingGeneratedPages(baseDir string, generators map[string]string) ([]string, error) {
	pages := make([]string, 0, len(generators))
	for page := range generators {
		info, err := os.Stat(filepath.Join(baseDir, "wiki", filepath.FromSlash(page)))
		if err == nil {
			if info.Mode().IsRegular() {
				pages = append(pages, page)
			}
			continue
		}
		if !os.IsNotExist(err) {
			return nil, err
		}
	}
	sort.Strings(pages)
	return pages, nil
}

func runAgents(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "install" {
		fmt.Fprintln(stderr, "agents: expected install subcommand")
		return 2
	}
	fs := flag.NewFlagSet("agents install", flag.ContinueOnError)
	fs.SetOutput(stderr)
	target := fs.String("target", "all", "assistant target")
	scope := fs.String("scope", "project", "installation scope")
	force := fs.Bool("force", false, "normalize complete duplicate managed blocks")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "agents install: unexpected positional arguments")
		return 2
	}
	root, err := repo.FindRootFrom(".", os.Getwd)
	if err != nil {
		fmt.Fprintf(stderr, "agents install: %v\n", err)
		return 1
	}
	cfg, err := loadConfig(root)
	if err != nil {
		fmt.Fprintf(stderr, "agents install: %v\n", err)
		return 1
	}
	result, err := agentfiles.Install(ctx, agentfiles.Options{
		Root: root, Config: cfg, Target: *target, Scope: *scope, Force: *force,
	})
	if err != nil {
		fmt.Fprintf(stderr, "agents install: %v\n", err)
		return 1
	}
	for _, file := range result.Files {
		if file.Changed {
			fmt.Fprintf(stdout, "agents install: updated %s\n", file.Path)
		} else {
			fmt.Fprintf(stdout, "agents install: already installed in %s\n", file.Path)
		}
	}
	return 0
}

func runInit(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(stderr)
	wikiDir := fs.String("wiki-dir", ".personalwiki", "directory for PersonalWiki artifacts")
	harness := fs.String("harness", "none", "default generation harness")
	noAgentFiles := fs.Bool("no-agent-files", false, "skip assistant instruction block management")
	force := fs.Bool("force", false, "overwrite existing config")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	root, err := repo.FindRootFrom(".", os.Getwd)
	if err != nil {
		fmt.Fprintf(stderr, "init: %v\n", err)
		return 1
	}

	cfg := config.Default()
	cfg.WikiDir = *wikiDir
	cfg.Harness = *harness
	cfg.NoAgentFiles = *noAgentFiles
	if err := validateWikiDir(cfg.WikiDir); err != nil {
		fmt.Fprintf(stderr, "init: %v\n", err)
		return 1
	}

	if err := config.Init(ctx, root, cfg, config.InitOptions{Force: *force}); err != nil {
		fmt.Fprintf(stderr, "init: %v\n", err)
		return 1
	}
	if err := writeConfigLocation(root, cfg.WikiDir); err != nil {
		fmt.Fprintf(stderr, "init: write config location: %v\n", err)
		return 1
	}

	fmt.Fprintf(stdout, "wrote %s/config.yaml\nnext: personalwiki scan\n", *wikiDir)
	return 0
}

func runScan(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("scan", flag.ContinueOnError)
	fs.SetOutput(stderr)
	jsonOut := fs.Bool("json", false, "print machine-readable status")
	changedOnly := fs.Bool("changed-only", false, "scan only changed files")
	language := fs.String("language", "", "limit scan to a language")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *changedOnly {
		fmt.Fprintln(stderr, "scan: --changed-only is not implemented yet")
		return 2
	}
	if *language != "" {
		fmt.Fprintln(stderr, "scan: --language is not implemented yet")
		return 2
	}
	root, err := repo.FindRootFrom(".", os.Getwd)
	if err != nil {
		fmt.Fprintf(stderr, "scan: %v\n", err)
		return 1
	}
	cfg, err := loadConfig(root)
	if err != nil {
		fmt.Fprintf(stderr, "scan: %v\n", err)
		return 1
	}
	result, err := scanner.Run(ctx, scanner.Options{Root: root, Config: cfg})
	if err != nil {
		fmt.Fprintf(stderr, "scan: %v\n", err)
		return 1
	}
	if *jsonOut {
		fmt.Fprintf(stdout, "{\"command\":\"scan\",\"files\":%d,\"errors\":%d,\"index_hash\":%q}\n", result.FileCount, result.ErrorCount, result.State.IndexHash)
		return 0
	}
	fmt.Fprintf(stdout, "scan: indexed %d files, %d errors\n", result.FileCount, result.ErrorCount)
	return 0
}

func runGenerate(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("generate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	harnessName := fs.String("harness", "", "generation harness")
	dryRun := fs.Bool("dry-run", false, "print planned writes without writing")
	noScan := fs.Bool("no-scan", false, "skip scan before generation")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	root, err := repo.FindRootFrom(".", os.Getwd)
	if err != nil {
		fmt.Fprintf(stderr, "generate: %v\n", err)
		return 1
	}
	cfg, err := loadConfig(root)
	if err != nil {
		fmt.Fprintf(stderr, "generate: %v\n", err)
		return 1
	}
	selectedHarness := *harnessName
	if selectedHarness == "" {
		selectedHarness = cfg.Harness
	}
	if selectedHarness == "" {
		selectedHarness = "none"
	}
	if !*noScan {
		if _, err := scanner.Run(ctx, scanner.Options{Root: root, Config: cfg}); err != nil {
			fmt.Fprintf(stderr, "generate: scan: %v\n", err)
			return 1
		}
	}
	var result wiki.GenerateResult
	switch selectedHarness {
	case "none":
		result, err = wiki.GenerateNone(ctx, wiki.GenerateOptions{Root: root, Config: cfg, DryRun: *dryRun})
	case "claude", "codex", "opencode":
		selected := generationHarness(selectedHarness)
		if !*dryRun {
			if _, err := selected.Detect(ctx); err != nil {
				fmt.Fprintf(stderr, "generate: %s not available: %v\n", selectedHarness, err)
				return 1
			}
		}
		result, err = wiki.GenerateHarness(ctx, wiki.HarnessOptions{Root: root, Config: cfg, DryRun: *dryRun, Harness: selected})
	default:
		fmt.Fprintf(stderr, "generate: harness %q is not implemented yet\n", selectedHarness)
		return 2
	}
	if err != nil {
		fmt.Fprintf(stderr, "generate: %v\n", err)
		return 1
	}
	if selectedHarness != "none" && !*dryRun {
		report, err := verify.Run(verify.Options{Root: root, Config: cfg})
		if err != nil {
			fmt.Fprintf(stderr, "generate: verify: %v\n", err)
			return 1
		}
		if len(report.Errors) > 0 {
			fmt.Fprintf(stderr, "generate: verify after harness generation: %d errors\n", len(report.Errors))
			return 1
		}
	}
	if *dryRun {
		fmt.Fprintf(stdout, "generate: would write %s\n", strings.Join(result.Pages, ", "))
		return 0
	}
	fmt.Fprintf(stdout, "generate: wrote %s\n", strings.Join(result.Pages, ", "))
	return 0
}

func generationHarness(name string) harness.Harness {
	switch name {
	case "claude":
		return harness.NewClaude()
	case "codex":
		return harness.NewCodex()
	case "opencode":
		return harness.NewOpenCode()
	default:
		return nil
	}
}

func loadConfig(root string) (config.Config, error) {
	cfg := config.Default()
	locationPath := filepath.Join(root, filepath.FromSlash(configLocationFile))
	if content, err := os.ReadFile(locationPath); err == nil {
		wikiDir := strings.TrimSpace(string(content))
		if err := validateWikiDir(wikiDir); err != nil {
			return config.Config{}, fmt.Errorf("invalid config location: %w", err)
		}
		cfg.WikiDir = filepath.ToSlash(wikiDir)
	} else if !os.IsNotExist(err) {
		return config.Config{}, err
	}
	configPath := filepath.Join(root, filepath.FromSlash(cfg.WikiDir), "config.yaml")
	if loaded, err := config.Load(configPath); err == nil {
		if loaded.WikiDir != cfg.WikiDir {
			return config.Config{}, fmt.Errorf("config wiki_dir %q does not match location %q", loaded.WikiDir, cfg.WikiDir)
		}
		return loaded, nil
	} else if !os.IsNotExist(err) {
		return config.Config{}, err
	}
	return cfg, nil
}

func writeConfigLocation(root, wikiDir string) error {
	locationPath := filepath.Join(root, filepath.FromSlash(configLocationFile))
	if wikiDir == config.Default().WikiDir {
		if err := os.Remove(locationPath); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if err := validateWikiDir(wikiDir); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(locationPath), 0o755); err != nil {
		return err
	}
	return os.WriteFile(locationPath, []byte(filepath.ToSlash(wikiDir)+"\n"), 0o644)
}

func validateWikiDir(wikiDir string) error {
	if wikiDir == "" || filepath.IsAbs(wikiDir) || filepath.Clean(wikiDir) != wikiDir || wikiDir == "." || wikiDir == ".." || strings.HasPrefix(wikiDir, ".."+string(filepath.Separator)) {
		return fmt.Errorf("wiki directory %q must be a clean project-relative path", wikiDir)
	}
	return nil
}

func runVerify(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	fs.SetOutput(stderr)
	strict := fs.Bool("strict", false, "exit non-zero when errors are present")
	jsonOut := fs.Bool("json", false, "print machine-readable report")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	root, err := repo.FindRootFrom(".", os.Getwd)
	if err != nil {
		fmt.Fprintf(stderr, "verify: %v\n", err)
		return 1
	}
	cfg, err := loadConfig(root)
	if err != nil {
		fmt.Fprintf(stderr, "verify: %v\n", err)
		return 1
	}
	report, err := verify.Run(verify.Options{Root: root, Config: cfg})
	if err != nil {
		fmt.Fprintf(stderr, "verify: %v\n", err)
		return 1
	}
	if *jsonOut {
		content, err := report.JSON()
		if err != nil {
			fmt.Fprintf(stderr, "verify: %v\n", err)
			return 1
		}
		if _, err := fmt.Fprintf(stdout, "%s\n", content); err != nil {
			fmt.Fprintf(stderr, "verify: write report: %v\n", err)
			return 1
		}
	} else {
		if _, err := fmt.Fprint(stdout, report.Text()); err != nil {
			fmt.Fprintf(stderr, "verify: write report: %v\n", err)
			return 1
		}
	}
	if *strict && len(report.Errors) > 0 {
		return 1
	}
	return 0
}
