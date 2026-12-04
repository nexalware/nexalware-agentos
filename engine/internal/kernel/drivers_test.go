package kernel

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readDrivers(t *testing.T, manifest string, env map[string]string) (Snapshot, error) {
	t.Helper()
	dir := t.TempDir()
	config := filepath.Join(dir, "nexalware.toml")
	if err := os.WriteFile(config, []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	return ReadSettings(Files{Config: config, Env: filepath.Join(dir, ".env"), Base: env}, nil)
}

func TestDriverManifestIsResolved(t *testing.T) {
	snap, err := readDrivers(t, `
[drivers.acme-llm]
kind = "model"
command = ["./drivers/acme-llm", "--fast"]
secrets = ["ACME_API_KEY", "ACME_REGION"]
`, map[string]string{"ACME_API_KEY": "k1", "OPENAI_API_KEY": "not-passed"})
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Drivers) != 1 {
		t.Fatalf("drivers = %+v", snap.Drivers)
	}
	d := snap.Drivers[0]
	if !filepath.IsAbs(d.Command[0]) || !strings.HasSuffix(d.Command[0], filepath.Join("drivers", "acme-llm")) || d.Command[1] != "--fast" {
		t.Errorf("command = %q", d.Command)
	}
	if len(d.Secrets) != 1 || d.Secrets["ACME_API_KEY"] != "k1" {
		t.Errorf("secrets = %v", d.Secrets)
	}
	if len(d.Missing) != 1 || d.Missing[0] != "ACME_REGION" {
		t.Errorf("missing = %v", d.Missing)
	}
}

func TestDriverManifestIsRefused(t *testing.T) {
	cases := map[string]string{
		"bad name":        "[drivers.Acme]\nkind = \"model\"\ncommand = [\"x\"]",
		"reserved name":   "[drivers.nexalware]\nkind = \"model\"\ncommand = [\"x\"]",
		"unknown kind":    "[drivers.acme]\nkind = \"channel\"\ncommand = [\"x\"]",
		"no command":      "[drivers.acme]\nkind = \"model\"",
		"engine token":    "[drivers.acme]\nkind = \"model\"\ncommand = [\"x\"]\nsecrets = [\"NEXALWARE_ENGINE_TOKEN\"]",
		"socket variable": "[drivers.acme]\nkind = \"model\"\ncommand = [\"x\"]\nsecrets = [\"NEXALWARE_DRIVER_SOCKET\"]",
		"bad secret":      "[drivers.acme]\nkind = \"model\"\ncommand = [\"x\"]\nsecrets = [\"A-B\"]",
		"misspelt key":    "[drivers.acme]\nkind = \"model\"\ncomand = [\"x\"]",
	}
	for name, manifest := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := readDrivers(t, manifest, map[string]string{}); err == nil {
				t.Error("accepted")
			}
		})
	}
}

func TestDriverKindNeedsAModule(t *testing.T) {
	dir := t.TempDir()
	config := filepath.Join(dir, "nexalware.toml")
	if err := os.WriteFile(config, []byte("[drivers.acme]\nkind = \"model\"\ncommand = [\"x\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var events []string
	k := New(Options{Files: Files{Config: config, Env: filepath.Join(dir, ".env")}, Modules: []Module{&greeter{name: "greeter", events: &events}}})
	err := k.Run(t.Context())
	if err == nil || !strings.Contains(err.Error(), `no module of this engine serves "model" drivers`) {
		t.Errorf("err = %v", err)
	}
}
