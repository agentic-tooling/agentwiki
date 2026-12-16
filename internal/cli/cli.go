package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/agentic-tooling/agentwiki/internal/agentfiles"
	"github.com/agentic-tooling/agentwiki/internal/buildinfo"
	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/diagram"
	"github.com/agentic-tooling/agentwiki/internal/harness"
	"github.com/agentic-tooling/agentwiki/internal/index"
	"github.com/agentic-tooling/agentwiki/internal/repo"
	"github.com/agentic-tooling/agentwiki/internal/scanner"
	"github.com/agentic-tooling/agentwiki/internal/update"
	"github.com/agentic-tooling/agentwiki/internal/verify"
	"github.com/agentic-tooling/agentwiki/internal/wiki"
)

const usage = `agentwiki init      [--wiki-dir DIR] [--harness NAME] [--model MODEL] [--timeout DURATION] [--no-agent-files] [--force]
agentwiki scan      [--json] [--changed-only] [--language LANG]
agentwiki generate  [--harness claude|codex|opencode|none] [--model MODEL] [--timeout DURATION] [--dry-run] [--no-scan] [--pages GLOB] [--no-prose] [--no-render] [--allow-renderer TEMPLATE] [--json]
agentwiki verify    [--strict] [--json]
agentwiki agents install [--target claude|codex|opencode|all] [--scope project] [--force]
agentwiki update [--plan] [--json] [--timeout DURATION] [--allow-renderer TEMPLATE]
agentwiki project   init|add|show|collect|verify|generate|data-flow|infrastructure|export [--docs DIR] [ID]
agentwiki version
`

const (
	configLocationFile       = config.DefaultWikiDir + "/location"
	legacyConfigLocationFile = config.LegacyWikiDir + "/location"
)

type configState struct {
	defaultWikiDir string
	locationFile   string
	legacy         bool
	active         bool
}

var (
	defaultConfigState = configState{defaultWikiDir: config.DefaultWikiDir, locationFile: configLocationFile}
	legacyConfigState  = configState{defaultWikiDir: config.LegacyWikiDir, locationFile: legacyConfigLocationFile, legacy: true}
)

// Run executes the CLI and returns a process exit code.
func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}

	switch args[0] {
	case "--version", "version":
		fmt.Fprint(stdout, buildinfo.Resolve().String())
		return 0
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
	case "project":
		return runProject(ctx, args[1:], stdout, stderr)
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
	timeoutValue := fs.String("timeout", "", "per-harness invocation timeout, e.g. 2m30s")
	allowedRenderer := fs.String("allow-renderer", os.Getenv("AGENTWIKI_ALLOWED_RENDERER"), "approve this exact diagram renderer template")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "update: unexpected positional arguments")
		return 2
	}
	commandName := "update"
	if *planOnly {
		commandName = "update --plan"
	}
	root, err := repo.FindRootFrom(".", os.Getwd)
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", commandName, err)
		return 1
	}
	cfg, err := loadConfig(root)
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", commandName, err)
		return 1
	}
	timeoutSet := flagWasSet(fs, "timeout")
	resolvedTimeout, err := resolveTimeout(*timeoutValue, timeoutSet, cfg.HarnessTimeout)
	if err != nil {
		fmt.Fprintf(stderr, "%s: --timeout %v\n", commandName, err)
		return 2
	}
	baseDir := filepath.Join(root, filepath.FromSlash(cfg.WikiDir))
	previous, err := index.Load(baseDir)
	if err != nil {
		fmt.Fprintf(stderr, "%s: load persisted index: %v\n", commandName, err)
		return 1
	}
	current, err := scanner.Collect(ctx, scanner.Options{Root: root, Config: cfg})
	if err != nil {
		fmt.Fprintf(stderr, "%s: collect current index: %v\n", commandName, err)
		return 1
	}

	dependencies, dependencyErr := update.LoadDependencies(baseDir)
	diagrams := cfg.ResolvedDiagrams()
	planOptions := update.PlanOptions{
		Previous:          previous,
		Current:           current,
		CurrentGenerators: wiki.GeneratorVersions([]index.Snapshot{previous.Snapshot(), current}, cfg),
		CurrentHarness:    cfg.Harness,
		CurrentModel:      cfg.Model,
		ModuleOptions:     wiki.ModuleOptions(cfg),
		Links:             cfg.Links,
		DiagramOptions:    &diagrams,
	}
	if dependencyErr == nil {
		planOptions.Dependencies = dependencies.Pages
		if cfg.ArchitectureStrategy == config.ArchitectureSectioned &&
			slices.ContainsFunc(dependencies.Pages, func(page update.PageDependency) bool { return page.Page == wiki.ArchitecturePage }) {
			planOptions.ArchitectureSectionInputHash, err = wiki.SectionedArchitectureInputHash(current, cfg.Harness, cfg.Model)
			if err != nil {
				_, _ = fmt.Fprintf(stderr, "%s: hash architecture prompts: %v\n", commandName, err)
				return 1
			}
		}
		planOptions.CurrentPageOutputs, planOptions.ArchitectureModuleLinks, err = currentPageOutputs(baseDir, dependencies.Pages)
		if err != nil {
			fmt.Fprintf(stderr, "%s: read current page outputs: %v\n", commandName, err)
			return 1
		}
		if err := applySuccessfulStateFallback(baseDir, dependencies, planOptions.CurrentPageOutputs, &planOptions); err != nil {
			fmt.Fprintf(stderr, "%s: inspect successful baseline: %v\n", commandName, err)
			return 1
		}
	} else {
		planOptions.FallbackPages, err = existingGeneratedPages(baseDir, planOptions.CurrentGenerators)
		if err != nil {
			fmt.Fprintf(stderr, "%s: inspect generated pages: %v\n", commandName, err)
			return 1
		}
		if len(planOptions.FallbackPages) == 0 {
			fmt.Fprintf(stderr, "%s: load page dependencies: %v\n", commandName, dependencyErr)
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
		fmt.Fprintf(stderr, "%s: %v\n", commandName, err)
		return 1
	}
	if *planOnly {
		if *jsonOut {
			if err := writeJSON(stdout, updatePlan); err != nil {
				fmt.Fprintf(stderr, "update --plan: encode JSON: %v\n", err)
				return 1
			}
			return 0
		}
		writePlan(stdout, updatePlan)
		return 0
	}
	if err := wiki.PreflightDiagramPaths(wiki.GenerateOptions{Root: root, Config: cfg}, current); err != nil {
		_, _ = fmt.Fprintf(stderr, "update: %v\n", err)
		return 1
	}
	if updatePlan.AlreadyCurrent {
		if *jsonOut {
			result := wiki.UpdateResult{Command: "update", AlreadyCurrent: true, EvaluatedPages: []string{}, ChangedPages: []string{}}
			if err := writeJSON(stdout, result); err != nil {
				fmt.Fprintf(stderr, "update: encode JSON: %v\n", err)
				return 1
			}
		} else {
			fmt.Fprintln(stdout, "update: already current")
		}
		return 0
	}
	selectedHarnessName := cfg.Harness
	if selectedHarnessName == "" {
		selectedHarnessName = "none"
	}
	var selectedHarness harness.Harness
	harnessPages := plannedHarnessPages(updatePlan)
	if len(harnessPages) > 0 {
		if selectedHarnessName == "none" {
			fmt.Fprintln(stderr, "update: architecture.md is affected but no harness is configured")
			return 1
		}
		if err := validateUpdateModel(dependencies, harnessPages, cfg.Model); err != nil {
			fmt.Fprintf(stderr, "update: %v\n", err)
			return 1
		}
		selectedHarness = generationHarness(selectedHarnessName)
		if selectedHarness == nil {
			fmt.Fprintf(stderr, "update: harness %q is not implemented\n", selectedHarnessName)
			return 2
		}
		if _, err := selectedHarness.Detect(ctx); err != nil {
			fmt.Fprintf(stderr, "update: %s not available: %v\n", selectedHarnessName, err)
			return 1
		}
	}
	result, err := wiki.ApplyUpdate(ctx, wiki.UpdateOptions{
		Root: root, Config: cfg, Current: current, Plan: updatePlan, Dependencies: dependencies,
		DependencyValid: dependencyErr == nil, Harness: selectedHarness, Model: cfg.Model, Timeout: resolvedTimeout,
		Render: wiki.RenderOptions{AllowedTemplate: *allowedRenderer, Timeout: resolvedTimeout},
	})
	if err != nil {
		fmt.Fprintf(stderr, "update: %v\n", err)
		return 1
	}
	if *jsonOut {
		if err := writeJSON(stdout, result); err != nil {
			fmt.Fprintf(stderr, "update: encode JSON: %v\n", err)
			return 1
		}
		return 0
	}
	if len(result.ChangedPages) == 0 {
		fmt.Fprintf(stdout, "update: evaluated %d pages; page bytes already current\n", len(result.EvaluatedPages))
	} else {
		fmt.Fprintf(stdout, "update: wrote %s\n", strings.Join(result.ChangedPages, ", "))
	}
	if len(result.ChangedDiagrams) > 0 {
		fmt.Fprintf(stdout, "update: wrote diagrams %s\n", strings.Join(result.ChangedDiagrams, ", "))
	}
	if len(result.RemovedDiagrams) > 0 {
		fmt.Fprintf(stdout, "update: removed diagrams %s\n", strings.Join(result.RemovedDiagrams, ", "))
	}
	if len(result.DiagramsRendered) > 0 {
		_, _ = fmt.Fprintf(stdout, "update: rendered diagrams %s\n", strings.Join(result.DiagramsRendered, ", "))
	}
	fmt.Fprintf(stdout, "update: verified %d pages with %d warnings\n", result.Verification.Pages, len(result.Verification.Warnings))
	for _, item := range result.ProseDiscarded {
		fmt.Fprintf(stderr, "update: discarded prose for %s: %s\n", item.Page, item.Reason)
	}
	return 0
}

func currentPageOutputs(baseDir string, dependencies []update.PageDependency) (map[string]string, []string, error) {
	outputs := make(map[string]string, len(dependencies))
	var architectureLinks []string
	for _, dependency := range dependencies {
		pagePath := filepath.Join(baseDir, "wiki", filepath.FromSlash(dependency.Page))
		info, err := os.Lstat(pagePath)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return nil, nil, fmt.Errorf("page %s is not a real regular file", dependency.Page)
		}
		content, err := os.ReadFile(pagePath)
		if err != nil {
			return nil, nil, err
		}
		outputs[dependency.Page] = update.HashBytes(content)
		if dependency.Page == wiki.ArchitecturePage {
			architectureLinks = verify.ModuleLinkTargets(dependency.Page, content)
		}
	}
	return outputs, architectureLinks, nil
}

func applySuccessfulStateFallback(baseDir string, dependencies update.DependencyState, outputs map[string]string, options *update.PlanOptions) error {
	successful, err := update.LoadSuccessfulState(baseDir)
	if os.IsNotExist(err) {
		return nil
	}
	reason := ""
	if err != nil {
		reason = "invalid_successful_state"
	} else {
		dependencyHash, hashErr := update.DependencyHash(dependencies)
		if hashErr != nil {
			return hashErr
		}
		if successful.IndexHash != options.Previous.State.IndexHash || successful.PageDependencyHash != dependencyHash || !sameMarkdownOutputs(successful.PageOutputs, outputs) {
			reason = "incomplete_previous_update"
		}
	}
	if reason == "" {
		return nil
	}
	pages, err := existingGeneratedPages(baseDir, options.CurrentGenerators)
	if err != nil {
		return err
	}
	options.FallbackPages = pages
	options.FallbackReason = reason
	return nil
}

// Diagram output drift can be repaired independently from the stored graph
// without replaying a previously successful Markdown or harness update.
func sameMarkdownOutputs(left, right map[string]string) bool {
	subset := func(a, b map[string]string) bool {
		for name, hash := range a {
			if !diagram.IsArtifactPath(name) && b[name] != hash {
				return false
			}
		}
		return true
	}
	return subset(left, right) && subset(right, left)
}

func plannedHarnessPages(plan update.Plan) map[string]bool {
	pages := make(map[string]bool)
	for _, planned := range plan.Pages {
		if (planned.Page == wiki.ArchitecturePage && !planned.RelinkOnly) || planned.RegenerateProse {
			pages[planned.Page] = true
		}
	}
	return pages
}

func writeJSON(output io.Writer, value any) error {
	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

func writePlan(stdout io.Writer, plan update.Plan) {
	if plan.AlreadyCurrent {
		fmt.Fprintf(stdout, "update plan: already current (%d changed inputs)\n", len(plan.Changes))
		return
	}
	fmt.Fprintf(stdout, "update plan: %d changed files, %d changed inputs, %d affected pages, %d affected diagrams\n", len(plan.ChangedFiles), len(plan.Changes), len(plan.Pages), len(plan.Diagrams))
	for _, page := range slices.Concat(plan.Pages, plan.Diagrams) {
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
	wikiDir := fs.String("wiki-dir", config.DefaultWikiDir, "directory for AgentWiki artifacts")
	harness := fs.String("harness", "none", "default generation harness")
	model := fs.String("model", "", "default harness model")
	timeoutValue := fs.String("timeout", config.DefaultHarnessTimeout.String(), "per-harness invocation timeout, e.g. 2m30s")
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
	state, err := discoverConfigState(root)
	if err != nil {
		fmt.Fprintf(stderr, "init: %v\n", err)
		return 1
	}
	wikiDirSet := false
	fs.Visit(func(item *flag.Flag) {
		if item.Name == "wiki-dir" {
			wikiDirSet = true
		}
	})
	if state.active && !wikiDirSet {
		existing, err := loadConfigState(root, state)
		if err != nil {
			fmt.Fprintf(stderr, "init: %v\n", err)
			return 1
		}
		*wikiDir = existing.WikiDir
	}
	if state.active && ((state.legacy && *wikiDir == config.DefaultWikiDir) || (!state.legacy && *wikiDir == config.LegacyWikiDir)) {
		fmt.Fprintf(stderr, "init: refusing to create %s while %s state is active; choose one state directory\n", *wikiDir, state.defaultWikiDir)
		return 1
	}
	if !state.active && *wikiDir == config.LegacyWikiDir {
		state = legacyConfigState
	}

	cfg := config.Default()
	cfg.WikiDir = *wikiDir
	cfg.Harness = *harness
	cfg.Model = *model
	cfg.NoAgentFiles = *noAgentFiles
	if err := validateWikiDir(cfg.WikiDir); err != nil {
		fmt.Fprintf(stderr, "init: %v\n", err)
		return 1
	}
	timeout, err := config.ParseHarnessTimeout(*timeoutValue)
	if err != nil {
		fmt.Fprintf(stderr, "init: --timeout %v\n", err)
		return 2
	}
	cfg.HarnessTimeout = timeout
	if err := validateModelForHarness(cfg.Harness, cfg.Model); err != nil {
		fmt.Fprintf(stderr, "init: %v\n", err)
		return 2
	}

	if err := config.Init(ctx, root, cfg, config.InitOptions{Force: *force}); err != nil {
		fmt.Fprintf(stderr, "init: %v\n", err)
		return 1
	}
	if err := writeConfigLocation(root, cfg.WikiDir, state); err != nil {
		fmt.Fprintf(stderr, "init: write config location: %v\n", err)
		return 1
	}

	fmt.Fprintf(stdout, "wrote %s/config.yaml\nnext: agentwiki scan\n", *wikiDir)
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
	model := fs.String("model", "", "one-run harness model")
	timeoutValue := fs.String("timeout", "", "per-harness invocation timeout, e.g. 2m30s")
	dryRun := fs.Bool("dry-run", false, "print planned writes without writing")
	noScan := fs.Bool("no-scan", false, "skip scan before generation")
	pagesPattern := fs.String("pages", "", "generate only wiki paths matching the glob")
	noProse := fs.Bool("no-prose", false, "write deterministic content without the harness")
	noRender := fs.Bool("no-render", false, "embed diagram source without rendering images")
	allowedRenderer := fs.String("allow-renderer", os.Getenv("AGENTWIKI_ALLOWED_RENDERER"), "approve this exact diagram renderer template")
	jsonOut := fs.Bool("json", false, "print machine-readable generation results")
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
	modelSet := flagWasSet(fs, "model")
	selectedModel := cfg.Model
	if modelSet {
		selectedModel = *model
	}
	if *noProse {
		selectedHarness = "none"
		selectedModel = ""
	}
	timeoutSet := flagWasSet(fs, "timeout")
	resolvedTimeout, err := resolveTimeout(*timeoutValue, timeoutSet, cfg.HarnessTimeout)
	if err != nil {
		fmt.Fprintf(stderr, "generate: --timeout %v\n", err)
		return 2
	}
	if err := validateModelForHarness(selectedHarness, selectedModel); err != nil {
		fmt.Fprintf(stderr, "generate: %v\n", err)
		return 2
	}
	genOpts := wiki.GenerateOptions{
		Root: root, Config: cfg, DryRun: *dryRun, PagesPattern: *pagesPattern,
		Render: wiki.RenderOptions{NoRender: *noRender, AllowedTemplate: *allowedRenderer, Timeout: resolvedTimeout},
	}
	if !*noScan {
		snapshot, err := scanner.Collect(ctx, scanner.Options{Root: root, Config: cfg})
		if err != nil {
			fmt.Fprintf(stderr, "generate: scan: %v\n", err)
			return 1
		}
		if !*dryRun {
			if err := wiki.PreflightDiagramPaths(genOpts, snapshot); err != nil {
				fmt.Fprintf(stderr, "generate: %v\n", err)
				return 1
			}
		}
		architectureSelected, _ := path.Match(*pagesPattern, wiki.ArchitecturePage)
		sectioned := cfg.ArchitectureStrategy == config.ArchitectureSectioned && selectedHarness != "none" &&
			(*pagesPattern == "" || architectureSelected)
		if !*dryRun && (sectioned || (!*noRender && cfg.ResolvedDiagrams().RendersImages())) {
			genOpts.Snapshot = &snapshot
		} else {
			baseDir := filepath.Join(root, filepath.FromSlash(cfg.WikiDir))
			if _, err := index.WriteSnapshot(baseDir, snapshot, time.Now().UTC()); err != nil {
				_, _ = fmt.Fprintf(stderr, "generate: scan: write index: %v\n", err)
				return 1
			}
		}
	}
	var result wiki.GenerateResult
	switch selectedHarness {
	case "none":
		result, err = wiki.GenerateNone(ctx, genOpts)
	case "claude", "codex", "opencode":
		selected := generationHarness(selectedHarness)
		harnessOpts := wiki.HarnessOptions{
			Root: root, Config: cfg, DryRun: *dryRun, Harness: selected, Model: selectedModel,
			Timeout: resolvedTimeout, PagesPattern: *pagesPattern, Render: genOpts.Render, Snapshot: genOpts.Snapshot,
		}
		needsHarness := true
		if !*dryRun && *pagesPattern != "" {
			preview := harnessOpts
			preview.DryRun = true
			planned, planErr := wiki.GenerateHarness(ctx, preview)
			if planErr != nil {
				fmt.Fprintf(stderr, "generate: %v\n", planErr)
				return 1
			}
			needsHarness = wiki.HasProsePages(planned.Pages)
		}
		if !*dryRun && needsHarness {
			if _, err := selected.Detect(ctx); err != nil {
				fmt.Fprintf(stderr, "generate: %s not available: %v\n", selectedHarness, err)
				return 1
			}
		}
		result, err = wiki.GenerateHarness(ctx, harnessOpts)
	default:
		fmt.Fprintf(stderr, "generate: harness %q is not implemented yet\n", selectedHarness)
		return 2
	}
	if err != nil {
		fmt.Fprintf(stderr, "generate: %v\n", err)
		return 1
	}
	if *jsonOut {
		output := struct {
			wiki.GenerateResult
			PagesPlanned    []string `json:"pages_planned,omitempty"`
			DiagramsPlanned []string `json:"diagrams_planned,omitempty"`
		}{GenerateResult: result}
		if *dryRun {
			output.PagesPlanned = result.Pages
			output.DiagramsPlanned = result.DiagramsWritten
			output.Pages = []string{}
			output.DiagramsWritten = []string{}
		}
		if err := writeJSON(stdout, output); err != nil {
			fmt.Fprintf(stderr, "generate: encode JSON: %v\n", err)
			return 1
		}
	} else if *dryRun {
		fmt.Fprintf(stdout, "generate: would write %s\n", strings.Join(slices.Concat(result.Pages, result.DiagramsWritten), ", "))
	} else {
		_, _ = fmt.Fprintf(stdout, "generate: wrote %s\n", strings.Join(slices.Concat(result.Pages, result.DiagramsWritten, result.DiagramsRendered), ", "))
		for _, item := range result.ProseDiscarded {
			fmt.Fprintf(stderr, "generate: discarded prose for %s: %s\n", item.Page, item.Reason)
		}
	}
	if len(result.ProseDiscarded) > 0 {
		return 2
	}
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
	state, err := discoverConfigState(root)
	if err != nil {
		return config.Config{}, err
	}
	return loadConfigState(root, state)
}

func discoverConfigState(root string) (configState, error) {
	newActive, err := configStateExists(root, defaultConfigState.defaultWikiDir)
	if err != nil {
		return configState{}, err
	}
	legacyActive, err := configStateExists(root, legacyConfigState.defaultWikiDir)
	if err != nil {
		return configState{}, err
	}
	if newActive && legacyActive {
		return configState{}, fmt.Errorf("both %s and %s contain AgentWiki state; remove one after choosing which state to keep", config.DefaultWikiDir, config.LegacyWikiDir)
	}
	if legacyActive {
		state := legacyConfigState
		state.active = true
		return state, nil
	}
	state := defaultConfigState
	state.active = newActive
	return state, nil
}

func configStateExists(root, dir string) (bool, error) {
	_, err := os.Lstat(filepath.Join(root, filepath.FromSlash(dir)))
	if err == nil {
		return true, nil
	}
	if os.IsNotExist(err) {
		return false, nil
	}
	return false, err
}

func loadConfigState(root string, state configState) (config.Config, error) {
	cfg := config.Default()
	cfg.WikiDir = state.defaultWikiDir
	locationPath := filepath.Join(root, filepath.FromSlash(state.locationFile))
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

func writeConfigLocation(root, wikiDir string, state configState) error {
	locationPath := filepath.Join(root, filepath.FromSlash(state.locationFile))
	if wikiDir == state.defaultWikiDir {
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

func flagWasSet(fs *flag.FlagSet, name string) bool {
	found := false
	fs.Visit(func(item *flag.Flag) {
		if item.Name == name {
			found = true
		}
	})
	return found
}

func resolveTimeout(value string, explicit bool, configured time.Duration) (time.Duration, error) {
	if explicit {
		return config.ParseHarnessTimeout(value)
	}
	if configured == 0 {
		return config.DefaultHarnessTimeout, nil
	}
	if err := config.ValidateHarnessTimeout(configured); err != nil {
		return 0, err
	}
	return configured, nil
}

func validateModelForHarness(harnessName, model string) error {
	if strings.TrimSpace(model) == "" {
		return nil
	}
	if harnessName == "" {
		harnessName = "none"
	}
	if harnessName == "none" {
		return errors.New("--model requires a claude, codex, or opencode harness; harness none does not use a model")
	}
	return nil
}

func validateUpdateModel(dependencies update.DependencyState, pages map[string]bool, currentModel string) error {
	if currentModel != "" {
		return nil
	}
	for _, dependency := range dependencies.Pages {
		if !pages[dependency.Page] {
			continue
		}
		previousModel := dependency.Model
		if dependency.Prose != nil {
			previousModel = dependency.Prose.Model
		}
		if previousModel != "" {
			return fmt.Errorf("%s was generated with one-run model %q, but no persistent model is configured; add model: %q to config.yaml before running update", dependency.Page, previousModel, previousModel)
		}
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
