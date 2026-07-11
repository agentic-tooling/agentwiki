package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/agentic-tooling/personalwiki/internal/config"
	"github.com/agentic-tooling/personalwiki/internal/harness"
	"github.com/agentic-tooling/personalwiki/internal/repo"
	"github.com/agentic-tooling/personalwiki/internal/scanner"
	"github.com/agentic-tooling/personalwiki/internal/verify"
	"github.com/agentic-tooling/personalwiki/internal/wiki"
)

const usage = `personalwiki init      [--wiki-dir DIR] [--harness NAME] [--no-agent-files] [--force]
personalwiki scan      [--json] [--changed-only] [--language LANG]
personalwiki generate  [--harness claude|codex|opencode|none] [--dry-run] [--no-scan]
personalwiki verify    [--strict] [--json]
`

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
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	default:
		fmt.Fprintf(stderr, "unknown command %q\n\n%s", args[0], usage)
		return 2
	}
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

	if err := config.Init(ctx, root, cfg, config.InitOptions{Force: *force}); err != nil {
		fmt.Fprintf(stderr, "init: %v\n", err)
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
	configPath := filepath.Join(root, filepath.FromSlash(cfg.WikiDir), "config.yaml")
	if loaded, err := config.Load(configPath); err == nil {
		return loaded, nil
	} else if !os.IsNotExist(err) {
		return config.Config{}, err
	}
	return cfg, nil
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
