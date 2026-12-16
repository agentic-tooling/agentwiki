package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/agentic-tooling/agentwiki/internal/project"
)

const projectUsage = `agentwiki project init [--docs DIR]
agentwiki project add  [--docs DIR] ID
agentwiki project show [--docs DIR] ID
agentwiki project collect [--docs DIR] [--from-checkouts] ID|PATH/TO/project.yaml
agentwiki project verify [--docs DIR] [--draft RUN] [--live] [--json] ID
agentwiki project generate [--docs DIR] [--draft RUN] [--harness NAME] [--preview] [--model MODEL] [--timeout DURATION] [--max-prompt-bytes N] ID
agentwiki project data-flow [--docs DIR] [--draft RUN] [--renderer PATH] [--puppeteer-config FILE] ID
agentwiki project infrastructure [--docs DIR] [--draft RUN] [--local] [--renderer PATH] [--puppeteer-config FILE] ID
agentwiki project export --docs DIR --output FILE.docx [--reference FILE.docx] ID
`

func runProject(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, projectUsage)
		return 2
	}
	command := args[0]
	wantArgs := 1
	switch command {
	case "help", "--help", "-h":
		if _, err := fmt.Fprint(stdout, projectUsage); err != nil {
			fmt.Fprintf(stderr, "project help: %v\n", err)
			return 1
		}
		return 0
	case "init":
		wantArgs = 0
	case "add", "show":
	case "collect", "verify":
		return runProjectEvidence(ctx, command, args[1:], stdout, stderr)
	case "generate":
		return runProjectGenerate(ctx, args[1:], stdout, stderr)
	case "data-flow":
		return runProjectDataFlow(ctx, args[1:], stdout, stderr)
	case "infrastructure":
		return runProjectInfrastructure(ctx, args[1:], stdout, stderr)
	case "export":
		return runProjectExport(ctx, args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "project: unknown command %q\n\n%s", command, projectUsage)
		return 2
	}
	flags := flag.NewFlagSet("project "+command, flag.ContinueOnError)
	flags.SetOutput(stderr)
	docs := flags.String("docs", ".", "documentation repository root")
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != wantArgs {
		fmt.Fprintf(stderr, "project %s: expected %d positional arguments\n\n%s", command, wantArgs, projectUsage)
		return 2
	}
	workspace, err := project.Open(*docs)
	if err != nil {
		fmt.Fprintf(stderr, "project %s: %v\n", command, err)
		return 1
	}
	var output string
	switch command {
	case "init":
		err = workspace.Init()
		output = "Project catalog ready in README.md\n"
	case "add":
		err = workspace.Add(flags.Arg(0))
		output = fmt.Sprintf("Added projects/%s/review.md\n", flags.Arg(0))
	case "show":
		output, err = workspace.ReadReview(flags.Arg(0))
	}
	err = errors.Join(err, workspace.Close())
	if err == nil {
		_, err = fmt.Fprint(stdout, output)
	}
	if err != nil {
		fmt.Fprintf(stderr, "project %s: %v\n", command, err)
		return 1
	}
	return 0
}
