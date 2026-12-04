// Package drivertemplate creates a working driver project for `nexalware agentos driver new`.
package drivertemplate

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"text/template"
)

//go:embed files/*.tmpl
var files embed.FS

var (
	namePattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	modulePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._~/-]{0,199}$`)
)

// outputs maps each kind's templates to the files they become.
var outputs = map[string]map[string]string{
	"model": {"main.go.tmpl": "main.go", "go.mod.tmpl": "go.mod", "README.md.tmpl": "README.md", "gitignore.tmpl": ".gitignore"},
	"tool":  {"tool_main.go.tmpl": "main.go", "go.mod.tmpl": "go.mod", "tool_README.md.tmpl": "README.md", "gitignore.tmpl": ".gitignore"},
}

// Options describe the project to create.
//
// Fields:
//
//	Name: The driver's name, also its nexalware.toml name and directory.
//	Kind: What it provides: "model" or "tool".
//	Dir: Where to create the project; it must not exist yet.
//	Module: The Go module path; empty uses example.com/<name>.
//	GoVersion: The go line of go.mod.
//	EnginePath: A local engine checkout to build against instead of the published one.
//	EngineSum: That engine's go.sum, copied so builds work without fetching checksums.
type Options struct {
	Name       string
	Kind       string
	Dir        string
	Module     string
	GoVersion  string
	EnginePath string
	EngineSum  []byte
}

// Generate writes the project. It refuses an existing directory so nothing is overwritten.
func Generate(opts Options) error {
	switch {
	case !namePattern.MatchString(opts.Name):
		return errors.New("a driver name must be 1-32 lowercase letters, digits or -, starting with a letter or digit")
	case outputs[opts.Kind] == nil:
		return fmt.Errorf("kind %q is not a driver kind; use -kind model or -kind tool", opts.Kind)
	}
	if opts.Module == "" {
		opts.Module = "example.com/" + opts.Name
	}
	if !modulePattern.MatchString(opts.Module) || strings.Contains(opts.Module, "..") {
		return fmt.Errorf("-module %q is not a Go module path", opts.Module)
	}
	if _, err := os.Stat(opts.Dir); err == nil {
		return fmt.Errorf("%s already exists; choose another name or -dir", opts.Dir)
	}
	if err := os.MkdirAll(opts.Dir, 0o755); err != nil {
		return err
	}
	for name, out := range outputs[opts.Kind] {
		tmpl, err := template.ParseFS(files, "files/"+name)
		if err != nil {
			return err
		}
		var buf bytes.Buffer
		if err := tmpl.Execute(&buf, opts); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(opts.Dir, out), buf.Bytes(), 0o644); err != nil {
			return err
		}
	}
	if opts.EnginePath != "" && len(opts.EngineSum) > 0 {
		return os.WriteFile(filepath.Join(opts.Dir, "go.sum"), opts.EngineSum, 0o644)
	}
	return nil
}
