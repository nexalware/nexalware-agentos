package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/dotenv"
	"github.com/nexalware/nexalware-agentos/engine/internal/kernel"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/agents"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/memory"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/tools"
	"github.com/nexalware/nexalware-agentos/engine/internal/termui"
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
	if info, _ := os.Stat(path); runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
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
		"# download_missing_ollama_models = false", "download_missing_ollama_models = true",
		"# most_agents_at_once = 256", "most_agents_at_once = 10").Replace(settingsTemplate)
	os.WriteFile(path, []byte(edited), 0o644)
	cfg, err := resolveModels(path, func(string) string { return "" })
	if err != nil || cfg.Timeout.Seconds() != 90 || !cfg.OllamaAutoPull {
		t.Fatalf("cfg=%+v err=%v", cfg, err)
	}
}

func TestEverySettingInTheFileIsKnown(t *testing.T) {
	var lines []string
	example, on := false, 0
	setting := regexp.MustCompile(`^# [a-z_]+ = `)
	for _, line := range strings.Split(settingsTemplate, "\n") {
		switch {
		case strings.HasPrefix(line, "# ["):
			example = true
		case strings.TrimSpace(line) == "":
			example = false
		case !example && setting.MatchString(line):
			line = strings.TrimPrefix(line, "# ")
			on++
		}
		lines = append(lines, line)
	}
	path := filepath.Join(t.TempDir(), "nexalware.toml")
	os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o644)
	if _, err := kernel.ReadSettings(kernel.Files{Config: path}, append([]kernel.Module{models.NewModule()}, otherModules()...)); err != nil {
		t.Fatalf("with every setting on: %v", err)
	}
	if on < 20 {
		t.Fatalf("only %d settings were turned on", on)
	}
}

func TestOldSettingNamesStillWork(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nexalware.toml")
	os.WriteFile(path, []byte("[models]\nollama_auto_pull = true\ncircuit_failure_threshold = 7\n"+
		"[[models.chat]]\nmodel = \"ollama/qwen3:8b\"\ntier = \"small\"\n[agents]\nmax_runs = 3\n[memory]\nurl_env = \"DB\"\n"), 0o644)
	modules := append([]kernel.Module{models.NewModule()}, otherModules()...)
	snap, err := kernel.ReadSettings(kernel.Files{Config: path}, modules)
	if err != nil {
		t.Fatal(err)
	}
	m := snap.Section("models").(*models.Settings)
	if !m.OllamaAutoPull || m.FailureThreshold != 7 || len(m.Chat) != 1 {
		t.Errorf("models = %+v", m)
	}
	if got := snap.Section("agents").(*agents.Settings).MaxRuns; got != 3 {
		t.Errorf("most_agents_at_once = %d", got)
	}
	if got := snap.Section("memory").(*memory.Settings).URLEnv; got != "DB" {
		t.Errorf("database_address_in_env = %q", got)
	}
	notes := strings.Join(snap.Renamed, "\n")
	for _, want := range []string{"models.ollama_auto_pull is now called models.download_missing_ollama_models",
		"agents.max_runs is now called agents.most_agents_at_once", "memory.url_env is now called memory.database_address_in_env"} {
		if !strings.Contains(notes, want) {
			t.Errorf("notes lack %q:\n%s", want, notes)
		}
	}

	os.WriteFile(path, []byte("[agents]\nmax_runs = 3\nmost_agents_at_once = 4\n"), 0o644)
	if _, err := kernel.ReadSettings(kernel.Files{Config: path}, modules); err == nil || !strings.Contains(err.Error(), "keep only most_agents_at_once") {
		t.Errorf("both names: %v", err)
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
		"✓  Created AGENTOS.md  your guide",
		"The full guide is in AGENTOS.md",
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
	if strings.Contains(again, "Engine started") || strings.Contains(again, ".gitignore") || strings.Contains(again, "Created AGENTOS.md") {
		t.Errorf("the second run repeated finished work:\n%s", again)
	}

	screen.Reset()
	broken := func(string) (*agentosv1.StatusResponse, bool, error) { return nil, false, errors.New("port in use") }
	if err := setUp(termui.NewPlain(&screen), broken); err == nil || !strings.Contains(screen.String(), "x  The engine did not start") ||
		!strings.Contains(screen.String(), "nexalware agentos engine logs") {
		t.Errorf("err = %v, screen:\n%s", err, screen.String())
	}
}

func TestTheGuideIsWrittenOnceAndNeverOverwritten(t *testing.T) {
	t.Chdir(t.TempDir())
	created, err := writeGuide(guidePath)
	if err != nil || !created {
		t.Fatalf("created = %v, %v", created, err)
	}
	content, _ := os.ReadFile(guidePath)
	for _, want := range []string{"Welcome to Nexalware AgentOS", "nexalware agentos models check", "agent.run()", "ask_in_terminal", "[tools.permissions]", "Keep it secret"} {
		if !strings.Contains(string(content), want) {
			t.Errorf("the guide does not mention %q", want)
		}
	}
	if err := os.WriteFile(guidePath, []byte("my own notes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if created, err := writeGuide(guidePath); err != nil || created {
		t.Fatalf("second write: %v, %v", created, err)
	}
	if kept, _ := os.ReadFile(guidePath); string(kept) != "my own notes" {
		t.Error("the guide overwrote the user's file")
	}
}

func TestInitMakesTheSecretsKeyOnceAndFillsAnEmptyOne(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	if _, _, err := writeEnv(path); err != nil {
		t.Fatal(err)
	}
	first, _ := dotenv.Parse(strings.NewReader(readFile(t, path)))
	key := first[tools.SecretsKeyName]
	if len(key) < 40 {
		t.Fatalf("key = %q", key)
	}
	if added, _, err := writeEnv(path); err != nil || len(added) != 0 {
		t.Fatalf("a second run added %v, %v", added, err)
	}
	again, _ := dotenv.Parse(strings.NewReader(readFile(t, path)))
	if again[tools.SecretsKeyName] != key {
		t.Error("the key changed")
	}
	if err := os.WriteFile(path, []byte("GROQ_API_KEY=abc\n"+tools.SecretsKeyName+"=\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	added, _, err := writeEnv(path)
	filled, _ := dotenv.Parse(strings.NewReader(readFile(t, path)))
	if err != nil || !slices.Contains(added, tools.SecretsKeyName) || len(filled[tools.SecretsKeyName]) < 40 || filled["GROQ_API_KEY"] != "abc" ||
		strings.Count(readFile(t, path), tools.SecretsKeyName+"=") != 1 {
		t.Errorf("an empty key: added %v, %v:\n%s", added, err, readFile(t, path))
	}
}

// readFile reads a file as text.
func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
