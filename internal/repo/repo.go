package repo

import (
	"errors"
	"os"
	"path/filepath"
)

// ErrNotFound means no repository root marker was found.
var ErrNotFound = errors.New("repository root not found")

// FindRoot returns the nearest ancestor containing a .git entry.
func FindRoot(start string) (string, error) {
	return FindRootFrom(start, os.Getwd)
}

// FindRootFrom returns the nearest ancestor containing a .git entry.
func FindRootFrom(start string, getwd func() (string, error)) (string, error) {
	if start == "" {
		start = "."
	}
	if !filepath.IsAbs(start) {
		wd, err := getwd()
		if err != nil {
			return "", err
		}
		start = filepath.Join(wd, start)
	}
	current, err := filepath.Abs(start)
	if err != nil {
		return "", err
	}

	for {
		if _, err := os.Stat(filepath.Join(current, ".git")); err == nil {
			return current, nil
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}

		parent := filepath.Dir(current)
		if parent == current {
			return "", ErrNotFound
		}
		current = parent
	}
}
