package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/agentic-tooling/agentwiki/internal/releasepolicy"
)

const (
	exitOK    = 0
	exitError = 1
	exitUsage = 2
)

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
	if err := flags.Parse(args); err != nil {
		return exitUsage
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(stderr, "next-version reads newline-delimited subjects from stdin")
		return exitUsage
	}

	subjects, err := readSubjects(stdin)
	if err != nil {
		fmt.Fprintf(stderr, "read subjects from stdin: %v\n", err)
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
	fmt.Fprintln(stderr, "       release-policy validate-tag vX.Y.Z")
	fmt.Fprintln(stderr, "       release-policy next-version [--latest vX.Y.Z] < subjects")
}
