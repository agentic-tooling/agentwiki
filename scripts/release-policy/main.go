package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/agentic-tooling/agentwiki/internal/releasepolicy"
)

const (
	exitOK    = 0
	exitError = 1
	exitUsage = 2
)

// PR #62 retained this .gitignore-only commit after v0.0.3. Issue #63
// records the exception so automatic releases can resume without rewriting main.
const (
	legacyIgnoreCommitID = "2033b274424148d474f4c422e271f57ec189cdc2"
	legacyIgnoreSubject  = "fixing ignore"
)

var commitIDPattern = regexp.MustCompile(`^[a-f0-9]{40}$`)

type historyCommit struct {
	id      string
	subject string
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stderr)
		return exitUsage
	}

	switch args[0] {
	case "validate-subject":
		return runValidateSubject(args[1:], stdin, stdout, stderr)
	case "validate-history":
		return runValidateHistory(args[1:], stdin, stdout, stderr)
	case "validate-tag":
		return runValidateTag(args[1:], stdout, stderr)
	case "next-version":
		return runNextVersion(args[1:], stdin, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "unknown command %q\n", args[0])
		printUsage(stderr)
		return exitUsage
	}
}

func runValidateHistory(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) != 0 {
		fmt.Fprintln(stderr, "validate-history reads NUL-delimited commit IDs and subjects from stdin")
		return exitUsage
	}
	commits, err := readGitLog(stdin)
	if err != nil {
		fmt.Fprintf(stderr, "read Git history: %v\n", err)
		return exitError
	}
	for _, commit := range commits {
		if _, err := releasepolicy.ParseSubject(commit.subject); err != nil {
			fmt.Fprintf(stderr, "commit %s subject %q must be a Conventional Commit subject: %v\n", commit.id, commit.subject, err)
			return exitError
		}
	}
	fmt.Fprintln(stdout, "valid")
	return exitOK
}

func runValidateSubject(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("validate-subject", flag.ContinueOnError)
	flags.SetOutput(stderr)
	prTitle := flags.Bool("pr-title", false, "validate as a pull request title")
	if err := flags.Parse(args); err != nil {
		return exitUsage
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(stderr, "validate-subject reads the subject from stdin")
		return exitUsage
	}

	subject, err := io.ReadAll(stdin)
	if err != nil {
		fmt.Fprintf(stderr, "read subject from stdin: %v\n", err)
		return exitError
	}
	raw := strings.TrimRight(string(subject), "\r\n")
	if *prTitle {
		err = releasepolicy.ValidatePRTitle(raw)
	} else {
		_, err = releasepolicy.ParseSubject(raw)
	}
	if err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return exitError
	}
	fmt.Fprintln(stdout, "valid")
	return exitOK
}

func runValidateTag(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("validate-tag", flag.ContinueOnError)
	flags.SetOutput(stderr)
	if err := flags.Parse(args); err != nil {
		return exitUsage
	}
	if flags.NArg() != 1 {
		fmt.Fprintln(stderr, "usage: release-policy validate-tag vX.Y.Z")
		return exitUsage
	}
	version, err := releasepolicy.ParseTag(flags.Arg(0))
	if err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return exitError
	}
	fmt.Fprintf(stdout, "valid tag %s\n", releasepolicy.FormatTag(version))
	return exitOK
}

func runNextVersion(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("next-version", flag.ContinueOnError)
	flags.SetOutput(stderr)
	latest := flags.String("latest", "", "latest vX.Y.Z release tag")
	gitLog := flags.Bool("git-log", false, "read NUL-delimited commit IDs and subjects instead of newline-delimited subjects")
	if err := flags.Parse(args); err != nil {
		return exitUsage
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(stderr, "next-version reads history from stdin")
		return exitUsage
	}

	var subjects []string
	var err error
	if *gitLog {
		subjects, err = readReleaseSubjects(stdin)
	} else {
		subjects, err = readSubjects(stdin)
	}
	if err != nil {
		fmt.Fprintf(stderr, "read history from stdin: %v\n", err)
		return exitError
	}
	result, err := releasepolicy.NextVersion(*latest, subjects)
	if err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return exitError
	}
	if result.NoRelease {
		fmt.Fprintln(stdout, "no release")
		return exitOK
	}
	fmt.Fprintf(stdout, "release %s\n", releasepolicy.FormatTag(result.Version))
	return exitOK
}

func readReleaseSubjects(stdin io.Reader) ([]string, error) {
	commits, err := readGitLog(stdin)
	if err != nil {
		return nil, err
	}
	subjects := make([]string, 0, len(commits))
	for _, commit := range commits {
		if commit.id == legacyIgnoreCommitID && commit.subject == legacyIgnoreSubject {
			continue
		}
		subjects = append(subjects, commit.subject)
	}
	return subjects, nil
}

// readGitLog decodes git log -z --format=%H%x00%s output.
func readGitLog(stdin io.Reader) ([]historyCommit, error) {
	reader := bufio.NewReader(stdin)
	var commits []historyCommit
	for {
		id, err := reader.ReadString(0)
		if errors.Is(err, io.EOF) && id == "" {
			return commits, nil
		}
		if err != nil {
			return nil, fmt.Errorf("read commit ID: %w", err)
		}
		id = id[:len(id)-1]
		if !commitIDPattern.MatchString(id) {
			return nil, fmt.Errorf("invalid commit ID %q", id)
		}
		subject, err := reader.ReadString(0)
		if err != nil {
			return nil, fmt.Errorf("read subject for commit %s: %w", id, err)
		}
		commits = append(commits, historyCommit{id: id, subject: subject[:len(subject)-1]})
	}
}

func readSubjects(stdin io.Reader) ([]string, error) {
	scanner := bufio.NewScanner(stdin)
	var subjects []string
	for scanner.Scan() {
		subjects = append(subjects, strings.TrimRight(scanner.Text(), "\r"))
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return subjects, nil
}

func printUsage(stderr io.Writer) {
	fmt.Fprintln(stderr, "usage: release-policy validate-subject [--pr-title] < subject")
	fmt.Fprintln(stderr, "       release-policy validate-history < git-log")
	fmt.Fprintln(stderr, "       release-policy validate-tag vX.Y.Z")
	fmt.Fprintln(stderr, "       release-policy next-version [--latest vX.Y.Z] [--git-log] < history")
}
