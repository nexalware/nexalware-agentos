package main

import (
	_ "embed"
	"errors"
	"io/fs"
	"os"
)

// guidePath is the guide nexalware agentos init writes beside .env and nexalware.toml.
const guidePath = "AGENTOS.md"

// guideText is the welcome guide for a new project: what init made, the first steps in order,
// and the commands in the order people use them.
//
//go:embed guide.md
var guideText string

// writeGuide creates AGENTOS.md, and reports whether it did; an existing file is never changed.
func writeGuide(path string) (bool, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err := f.WriteString(guideText); err != nil {
		f.Close()
		return false, err
	}
	return true, f.Close()
}
