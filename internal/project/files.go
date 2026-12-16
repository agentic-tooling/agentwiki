package project

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
)

type textFile struct {
	data   string
	mode   fs.FileMode
	exists bool
}

func readText(root *os.Root, name string) (textFile, error) {
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return textFile{}, nil
	}
	if err != nil {
		return textFile{}, err
	}
	if !info.Mode().IsRegular() {
		return textFile{}, fmt.Errorf("%s must be a regular file, without symlinks", name)
	}
	data, err := root.ReadFile(name)
	if err != nil {
		return textFile{}, err
	}
	return textFile{data: string(data), mode: info.Mode().Perm(), exists: true}, nil
}

func replaceText(root *os.Root, name string, previous textFile, data string) (err error) {
	if previous.exists && previous.data == data {
		return nil
	}
	const staged = lockDir + "/write.tmp"
	mode := fs.FileMode(0o644)
	if previous.exists {
		mode = previous.mode
	}
	if err := createText(root, staged, data, mode); err != nil {
		return err
	}
	defer func() {
		if removeErr := root.Remove(staged); !errors.Is(removeErr, fs.ErrNotExist) {
			err = errors.Join(err, removeErr)
		}
	}()
	if !previous.exists {
		// Link publishes the completed file only if the destination remains absent.
		return root.Link(staged, name)
	}
	if err := root.Chmod(staged, mode); err != nil {
		return err
	}
	current, err := readText(root, name)
	if err != nil {
		return err
	}
	if current != previous {
		return fmt.Errorf("%s changed during the update. Retry with the current version", name)
	}
	return root.Rename(staged, name)
}

func createText(root *os.Root, name, data string, mode fs.FileMode) error {
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, writeErr := file.WriteString(data)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return errors.Join(err, root.Remove(name))
	}
	return nil
}

func scaffold(id string) []struct{ name, data string } {
	return []struct{ name, data string }{
		{"project.yaml", fmt.Sprintf("version: 1\nproject: %q\nrepositories: []\n", id)},
		{reviewFile, "# " + id + "\n\n## Purpose and scope\n\n## Components\n\n## Request walkthrough\n\n## Data and storage\n\n## Deployment and releases\n\n## Open questions\n\n## Reviewed revisions\n"},
		{"context.md", "# Maintainer context\n\n## Business purpose\n\n## Data storage\n\n## Deployment\n"},
		{"diagrams/README.md", "# Diagrams\n\nKeep reviewed diagram sources and rendered assets here.\n"},
	}
}
