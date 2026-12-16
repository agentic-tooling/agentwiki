package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/project"
)

func runProjectGenerate(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("project generate", flag.ContinueOnError)
	flags.SetOutput(stderr)
	docs := flags.String("docs", ".", "documentation repository root")
	name := flags.String("harness", "none", "none, claude, codex, or opencode")
	timeout := flags.String("timeout", "", "per-harness timeout, e.g. 2m30s")
	var options project.ReviewOptions
	flags.StringVar(&options.Draft, "draft", "", "use the review and evidence in an existing local draft")
	flags.BoolVar(&options.Preview, "preview", false, "print the exact harness prompt without invoking the harness")
	flags.StringVar(&options.Model, "model", "", "model for the selected harness")
	flags.IntVar(&options.PromptBytes, "max-prompt-bytes", project.DefaultReviewPromptBytes, "maximum bytes in the harness prompt")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 1 {
		fmt.Fprintf(stderr, "project generate: expected one project argument\n\n%s", projectUsage)
		return 2
	}
	options.Harness = generationHarness(*name)
	if options.Harness == nil {
		switch {
		case *name != "none":
			fmt.Fprintf(stderr, "project generate: unknown harness %q\n", *name)
			return 2
		case options.Preview || flagWasSet(flags, "model") || flagWasSet(flags, "timeout") || flagWasSet(flags, "max-prompt-bytes"):
			fmt.Fprintln(stderr, "project generate: preview, model, timeout, and prompt budget require an explicit harness")
			return 2
		}
	}
	if err := project.ValidateReviewPromptBytes(options.PromptBytes); err != nil {
		fmt.Fprintf(stderr, "project generate: --max-prompt-bytes: %v\n", err)
		return 2
	}
	var err error
	options.Timeout, err = resolveTimeout(*timeout, flagWasSet(flags, "timeout"), config.DefaultHarnessTimeout)
	if err != nil {
		fmt.Fprintf(stderr, "project generate: --timeout %v\n", err)
		return 2
	}
	root, id, err := projectSelection(*docs, flags.Arg(0))
	if err != nil {
		fmt.Fprintf(stderr, "project generate: %v\n", err)
		return 2
	}
	workspace, err := project.Open(root)
	if err != nil {
		fmt.Fprintf(stderr, "project generate: %v\n", err)
		return 1
	}
	result, err := workspace.GenerateReview(ctx, id, options)
	if err := errors.Join(err, workspace.Close()); err != nil {
		fmt.Fprintf(stderr, "project generate: %v\n", err)
		return 1
	}
	if options.Preview {
		_, err = io.WriteString(stdout, result.Prompt)
	} else {
		_, err = fmt.Fprintln(stdout, result.Path)
		if err == nil && result.Omitted != 0 {
			_, err = fmt.Fprintf(stderr, "project generate: omitted %d evidence entries from the harness prompt\n", result.Omitted)
		}
	}
	if err != nil {
		fmt.Fprintf(stderr, "project generate: %v\n", err)
		return 1
	}
	return 0
}
