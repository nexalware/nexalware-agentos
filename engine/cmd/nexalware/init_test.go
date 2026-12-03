package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	agentosv1 "github.com/nexalware/agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/agentos/engine/internal/kernel"
	"github.com/nexalware/agentos/engine/internal/modules/models"
	"github.com/nexalware/agentos/engine/internal/termui"
)

func TestWriteEnvCreatesEveryOptionalSetting(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")

	added, created, err := writeEnv(path)

	if err != nil || !created || len(added) != len(providerVars)+len(engineVars) {
		t.Fatalf("added=%v created=%v err=%v", added, created, err)
	}
	content, _ := os.ReadFile(path)
	for _, v := range providerVars {
		if !strings.Contains(string(content), "\n"+v.name+"=\n") {
			t.Errorf("%s missing", v.name)
		}
	}
	if !strings.Contains(string(content), "leave the others empty") {
		t.Error("the optional-provider explanation is missing")
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want owner-only", info.Mode().Perm())
	}
}

func TestWriteEnvKeepsExistingValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	os.WriteFile(path, []byte("GROQ_API_KEY=gsk_mine\nMY_APP_SETTING=1\n"), 0o600)

	added, created, err := writeEnv(path)

	if err != nil || created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	content, _ := os.ReadFile(path)
	if !strings.HasPrefix(string(content), "GROQ_API_KEY=gsk_mine\nMY_APP_SETTING=1\n") {
		t.Errorf("existing lines changed:\n%s", content)
	}
	if strings.Count(string(content), "GROQ_API_KEY=") != 1 || strings.Contains(strings.Join(added, ","), "GROQ") {
		t.Error("an existing key was written again")
	}
	if again, _, _ := writeEnv(path); len(again) != 0 {
		t.Errorf("second run added %v", again)
	}
}

func TestProtectAddsOnlyMissingEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".gitignore")
	os.WriteFile(path, []byte("node_modules\n.env"), 0o644)

	added, err := protect(path)

	if err != nil || strings.Join(added, ",") != ".nexalware/" {
		t.Fatalf("added=%v err=%v", added, err)
	}
	content, _ := os.ReadFile(path)
	if string(content) != "node_modules\n.env\n# Nexalware AgentOS\n.nexalware/\n" {
		t.Errorf("content = %q", content)
	}
	if again, _ := protect(path); len(again) != 0 {
		t.Errorf("second run added %v", again)
	}
}

func TestSettingsFileChangesNothingUntilEdited(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nexalware.toml")
	if created, err := writeSettings(path); err != nil || !created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	getenv := func(name string) string {
		return map[string]string{"GROQ_API_KEY": "gsk", "OLLAMA_BASE_URL": "http://127.0.0.1:11434/v1"}[name]
	}
	withFile, err := resolveModels(path, getenv)
	if err != nil {
		t.Fatal(err)
	}
	without, _ := resolveModels(filepath.Join(dir, "missing.toml"), getenv)
	if !reflect.DeepEqual(withFile, without) {
		t.Fatalf("settings file changed the defaults:\n%+v\n%+v", withFile, without)
	}
}

func TestSettingsLinesWorkWhenUncommented(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nexalware.toml")
	edited := strings.NewReplacer("# timeout_seconds = 60", "timeout_seconds = 90",
		"# ollama_auto_pull = false", "ollama_auto_pull = true", "# max_runs = 256", "max_runs = 10").Replace(settingsTemplate)
	os.WriteFile(path, []byte(edited), 0o644)
	cfg, err := resolveModels(path, func(string) string { return "" })
	if err != nil || cfg.Timeout.Seconds() != 90 || !cfg.OllamaAutoPull {
		t.Fatalf("cfg=%+v err=%v", cfg, err)
	}
}

func TestSettingsFileIsNeverOverwritten(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nexalware.toml")
	os.WriteFile(path, []byte("[models]\ntimeout_seconds = 5\n"), 0o644)
	if created, err := writeSettings(path); err != nil || created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	if content, _ := os.ReadFile(path); string(content) != "[models]\ntimeout_seconds = 5\n" {
		t.Fatalf("file changed: %s", content)
	}
}

func resolveModels(path string, getenv func(string) string) (models.Resolved, error) {
	snap, err := kernel.ReadSettings(kernel.Files{Config: path}, append([]kernel.Module{models.NewModule()}, otherModules()...))
	if err != nil {
		return models.Resolved{}, err
	}
	return snap.Section("models").(*models.Settings).Resolve(getenv)
}

// TestNamedVoiceExampleWorksWhenUncommented checks the voices example in the settings file is valid.
func TestNamedVoiceExampleWorksWhenUncommented(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nexalware.toml")
	var lines []string
	inVoices := false
	for _, line := range strings.Split(settingsTemplate, "\n") {
		if strings.HasPrefix(line, "# [models.voices.") {
			inVoices = true
		}
		if inVoices && line == "" {
			inVoices = false
		}
		if inVoices {
			line = strings.TrimPrefix(line, "# ")
		}
		lines = append(lines, line)
	}
	os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o644)
	cfg, err := resolveModels(path, func(string) string { return "" })
	if err != nil || len(cfg.Voices["alisa"]) != 2 || cfg.Voices["alisa"][0].Voice != "diana" {
		t.Fatalf("voices=%+v err=%v", cfg.Voices, err)
	}
}

func TestInitExplainsEachStepInPlainWords(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, v := range providerVars {
		t.Setenv(v.name, "")
	}
	started := func(string) (*agentosv1.StatusResponse, bool, error) {
		return &agentosv1.StatusResponse{Providers: []string{"groq"}}, false, nil
	}
	var screen bytes.Buffer
	if err := setUp(termui.NewPlain(&screen), started); err != nil {
		t.Fatal(err)
	}
	first := screen.String()
	for _, want := range []string{
		"Let's set up AgentOS in this folder",
		"✓  Created .env  your API keys",
		"✓  Created nexalware.toml",
		"✓  Updated .gitignore  .env and .nexalware/ will never be committed",
		"✓  Engine started  running in the background, using Groq",
		"What you can build",
		"1  Add a key to .env",
		"2  Choose your models:  nexalware agentos models check",
		"from nexalware_agentos import models",
	} {
		if !strings.Contains(first, want) {
			t.Errorf("the first run does not say %q:\n%s", want, first)
		}
	}

	t.Setenv("GROQ_API_KEY", "set")
	screen.Reset()
	if err := setUp(termui.NewPlain(&screen), nil); err != nil {
		t.Fatal(err)
	}
	again := screen.String()
	for _, want := range []string{".env is ready", "Kept your nexalware.toml", "1  Choose your models"} {
		if !strings.Contains(again, want) {
			t.Errorf("the second run does not say %q:\n%s", want, again)
		}
	}
	if strings.Contains(again, "Engine started") || strings.Contains(again, ".gitignore") {
		t.Errorf("the second run repeated finished work:\n%s", again)
	}

	screen.Reset()
	broken := func(string) (*agentosv1.StatusResponse, bool, error) { return nil, false, errors.New("port in use") }
	if err := setUp(termui.NewPlain(&screen), broken); err == nil || !strings.Contains(screen.String(), "x  The engine did not start") ||
		!strings.Contains(screen.String(), "nexalware agentos engine logs") {
		t.Errorf("err = %v, screen:\n%s", err, screen.String())
	}
}
