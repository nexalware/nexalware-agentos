package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nexalware/nexalware-agentos/engine/internal/drivercheck"
	"github.com/nexalware/nexalware-agentos/engine/internal/drivertemplate"
)

func TestGeneratedDriversPassDriverTest(t *testing.T) {
	if testing.Short() {
		t.Skip("builds drivers")
	}
	engine, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	sum, err := os.ReadFile(filepath.Join(engine, "go.sum"))
	if err != nil {
		t.Fatal(err)
	}
	for kind, name := range map[string]string{"model": "acme-llm", "tool": "clock"} {
		t.Run(kind, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), name)
			if err := drivertemplate.Generate(drivertemplate.Options{
				Name: name, Kind: kind, Dir: dir, GoVersion: driverGoVersion, EnginePath: engine, EngineSum: sum,
			}); err != nil {
				t.Fatal(err)
			}
			for _, args := range [][]string{{"vet", "./..."}, {"build", "-o", programName(name), "."}} {
				cmd := exec.Command("go", args...)
				cmd.Dir = dir
				cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GOPROXY=off")
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("go %s: %v\n%s", strings.Join(args, " "), err, out)
				}
			}
			var out bytes.Buffer
			results, err := drivercheck.Run(context.Background(), drivercheck.Options{
				Kind: kind, Command: []string{filepath.Join(dir, name)}, Dir: dir, Verbose: true, Out: &out,
			})
			if err != nil {
				t.Fatalf("%v\n%s", err, out.String())
			}
			for _, r := range results {
				if r.Status == drivercheck.Skip && !strings.HasPrefix(r.Name, "voice/") {
					t.Errorf("%s was skipped: %s", r.Name, r.Detail)
				}
			}
			if kind == "tool" && !strings.Contains(out.String(), "PASS  tools/call") {
				t.Errorf("the tool was not called:\n%s", out.String())
			}
		})
	}
}

func TestDriverGoVersionMatchesTheEngine(t *testing.T) {
	data, err := os.ReadFile("../../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.ReplaceAll(string(data), "\r\n", "\n"), "\ngo "+driverGoVersion+"\n") {
		t.Errorf("driverGoVersion %s differs from the engine's go.mod", driverGoVersion)
	}
}

func TestGenerateRefusesBadInput(t *testing.T) {
	existing := t.TempDir()
	cases := map[string]drivertemplate.Options{
		"bad name":     {Name: "Acme", Kind: "model", Dir: filepath.Join(existing, "a")},
		"unknown kind": {Name: "acme", Kind: "channel", Dir: filepath.Join(existing, "b")},
		"existing dir": {Name: "acme", Kind: "model", Dir: existing},
		"bad module":   {Name: "acme", Kind: "model", Dir: filepath.Join(existing, "c"), Module: "../evil"},
	}
	for name, opts := range cases {
		if err := drivertemplate.Generate(opts); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
