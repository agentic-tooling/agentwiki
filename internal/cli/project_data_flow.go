package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/agentic-tooling/agentwiki/internal/project"
)

func runProjectDataFlow(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("project data-flow", flag.ContinueOnError)
	flags.SetOutput(stderr)
	docs := flags.String("docs", ".", "documentation repository root")
	var options project.DataFlowOptions
	flags.StringVar(&options.Draft, "draft", "", "use the review and evidence in an existing local draft")
	flags.StringVar(&options.Renderer, "renderer", "", "explicit local mmdc executable to render an export PNG")
	flags.StringVar(&options.PuppeteerConfig, "puppeteer-config", "", "local Chromium configuration for the renderer")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 1 || (options.PuppeteerConfig != "" && options.Renderer == "") {
		fmt.Fprintln(stderr, "agentwiki project data-flow [--docs DIR] [--draft RUN] [--renderer PATH] [--puppeteer-config FILE] ID")
		return 2
	}
	root, id, err := projectSelection(*docs, flags.Arg(0))
	if err != nil {
		fmt.Fprintf(stderr, "project data-flow: %v\n", err)
		return 2
	}
	workspace, err := project.Open(root)
	if err != nil {
		fmt.Fprintf(stderr, "project data-flow: %v\n", err)
		return 1
	}
	result, err := workspace.DataFlow(ctx, id, options)
	if err := errors.Join(err, workspace.Close()); err != nil {
		fmt.Fprintf(stderr, "project data-flow: %v\n", err)
		return 1
	}
	if _, err := fmt.Fprintln(stdout, result.Path); err != nil {
		fmt.Fprintf(stderr, "project data-flow: %v\n", err)
		return 1
	}
	if result.RenderError != nil {
		fmt.Fprintf(stderr, "project data-flow: %v. The Mermaid draft and table are available. Word export still needs a reviewed PNG and checksum record.\n", result.RenderError)
		return 1
	}
	return 0
}
