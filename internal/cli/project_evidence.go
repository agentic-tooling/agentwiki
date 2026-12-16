package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/agentic-tooling/agentwiki/internal/project"
)

func runProjectEvidence(ctx context.Context, command string, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("project "+command, flag.ContinueOnError)
	flags.SetOutput(stderr)
	docs := flags.String("docs", ".", "documentation repository root")
	options := project.VerifyOptions{Source: project.SourceOptions{LoadConfig: loadConfig}}
	var jsonOutput bool
	if command == "verify" {
		flags.StringVar(&options.Draft, "draft", "", "use a local draft run instead of approved evidence")
		flags.BoolVar(&options.Live, "live", false, "compare against the bound source checkouts")
		flags.BoolVar(&jsonOutput, "json", false, "print a machine-readable verification report")
	} else {
		flags.BoolVar(&options.Source.FromCheckouts, "from-checkouts", false, "index the bound checkouts in memory without source-side AgentWiki state")
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 1 {
		fmt.Fprintf(stderr, "project %s: expected one project argument\n\n%s", command, projectUsage)
		return 2
	}
	root, id, err := projectSelection(*docs, flags.Arg(0))
	if err != nil {
		fmt.Fprintf(stderr, "project %s: %v\n", command, err)
		return 2
	}
	workspace, err := project.Open(root)
	if err != nil {
		fmt.Fprintf(stderr, "project %s: %v\n", command, err)
		return 1
	}
	result := 0
	if command == "collect" {
		var staged string
		staged, err = workspace.Collect(ctx, id, options.Source)
		if err == nil {
			_, err = fmt.Fprintln(stdout, staged)
		}
	} else {
		report := workspace.Verify(ctx, id, options)
		if jsonOutput {
			err = writeJSON(stdout, report)
		} else {
			err = writeProjectVerification(stdout, report)
		}
		if !report.OK {
			result = 1
		}
	}
	if err := errors.Join(err, workspace.Close()); err != nil {
		fmt.Fprintf(stderr, "project %s: %v\n", command, err)
		return 1
	}
	return result
}

func projectSelection(docs, arg string) (string, string, error) {
	if filepath.Base(arg) != "project.yaml" {
		return docs, arg, nil
	}
	manifest := arg
	if !filepath.IsAbs(manifest) && docs != "." {
		manifest = filepath.Join(docs, manifest)
	}
	manifest, err := filepath.Abs(manifest)
	if err != nil {
		return "", "", err
	}
	projectDir := filepath.Dir(manifest)
	projects := filepath.Dir(projectDir)
	if filepath.Base(projects) != "projects" {
		return "", "", errors.New("project manifest must be under projects/ID/project.yaml")
	}
	root := filepath.Dir(projects)
	if docs != "." {
		docsRoot, err := filepath.Abs(docs)
		if err != nil {
			return "", "", err
		}
		if docsRoot != root {
			return "", "", errors.New("project manifest is outside the selected documentation root")
		}
	}
	return root, filepath.Base(projectDir), nil
}

func writeProjectVerification(output io.Writer, report project.VerificationReport) error {
	var summary strings.Builder
	fmt.Fprintf(&summary, "%s: %d citation(s) checked against recorded evidence\n", report.ProjectID, report.ValidCitations)
	if !report.LiveRequested {
		fmt.Fprintln(&summary, "Live source drift was not checked.")
	}
	for _, repo := range report.Repositories {
		fmt.Fprintf(&summary, "%s: %s\n", repo.ID, repo.Status)
	}
	for _, issue := range report.Issues {
		if issue.Repository != "" {
			fmt.Fprintf(&summary, "%s: ", issue.Repository)
		}
		fmt.Fprintf(&summary, "%s: %s\n", issue.Section, issue.Message)
	}
	_, err := io.WriteString(output, summary.String())
	return err
}
