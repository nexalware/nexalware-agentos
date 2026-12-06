package models

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nexalware/nexalware-agentos/engine/internal/kernel"
)

func env(values map[string]string) func(string) string {
	return func(k string) string { return values[k] }
}

func resolveFile(t *testing.T, content string, getenv func(string) string) (Resolved, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "nexalware.toml")
	os.WriteFile(path, []byte(content), 0o600)
	snap, err := kernel.ReadSettings(kernel.Files{Config: path}, []kernel.Module{NewModule()})
	if err != nil {
		return Resolved{}, err
	}
	return snap.Section("models").(*Settings).Resolve(getenv)
}

func TestZeroConfigEnablesProvidersWithKeys(t *testing.T) {
	cfg, err := resolveFile(t, "", env(map[string]string{
		"GROQ_API_KEY":    "gsk",
		"OLLAMA_BASE_URL": "http://127.0.0.1:11434/v1",
	}))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range cfg.Providers {
		names = append(names, p.Name+"="+p.MaxTokensField)
	}
	if got := strings.Join(names, ","); got != "groq=max_completion_tokens,ollama=max_tokens" {
		t.Errorf("providers = %s", got)
	}
	if cfg.AttemptTimeout != 30*time.Second || cfg.OllamaAutoPull {
		t.Errorf("defaults = %+v", cfg)
	}
}

func TestConfigFileProvidersAndSecretFiles(t *testing.T) {
	keyFile := filepath.Join(t.TempDir(), "key")
	os.WriteFile(keyFile, []byte("secret-from-file\n"), 0o600)
	cfg, err := resolveFile(t, `
[models]
fallback_models = ["groq/x"]
download_missing_ollama_models = true

[models.providers.acme-vllm]
kind = "openai_compatible"
base_url = "https://llm.acme.internal/v1/"
api_key_env = "ACME_KEY"
`, env(map[string]string{"ACME_KEY_FILE": keyFile, "GROQ_API_KEY": "ignored"}))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Providers) != 1 || !cfg.OllamaAutoPull {
		t.Fatalf("cfg = %+v", cfg)
	}
	p := cfg.Providers[0]
	if p.Name != "acme-vllm" || p.APIKey != "secret-from-file" || p.BaseURL != "https://llm.acme.internal/v1" {
		t.Errorf("provider = %+v", p)
	}
}

func TestUnsafeSettingsAreRefused(t *testing.T) {
	cases := map[string]string{
		"key over plain http":  "[models.providers.x]\nkind = \"openai_compatible\"\nbase_url = \"http://llm.example.com/v1\"\napi_key_env = \"X_KEY\"\n",
		"unknown field":        "[models]\ntimeout = 3\n",
		"unknown kind":         "[models.providers.x]\nkind = \"magic\"\n",
		"attempt over total":   "[models]\ntimeout_seconds = 10\nattempt_timeout_seconds = 20\n",
		"voice without voices": "[models.voices.alisa]\nuse = []\n",
		"bad voice name":       "[models.voices.alisa]\nuse = [{ voice = \"no spaces\" }]\n",
		"bad named voice":      "[models.voices.\"my voice\"]\nuse = [{ voice = \"diana\" }]\n",
		"unknown voice field":  "[models.voices.alisa]\nuse = [{ voice = \"diana\", speed = 2 }]\n",
	}
	for name, content := range cases {
		if _, err := resolveFile(t, content, env(map[string]string{"X_KEY": "k"})); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestPlainHTTPWithoutKeyOrToLoopbackIsAllowed(t *testing.T) {
	cfg, err := resolveFile(t, `
[models.providers.lan-ollama]
kind = "openai_compatible"
base_url = "http://192.168.1.20:11434/v1"

[models.providers.local-proxy]
kind = "openai_compatible"
base_url = "http://localhost:8000/v1"
api_key_env = "PROXY_KEY"
`, env(map[string]string{"PROXY_KEY": "k"}))
	if err != nil || len(cfg.Providers) != 2 {
		t.Fatalf("cfg=%+v err=%v", cfg, err)
	}
}

type modelsProject struct {
	files kernel.Files
}

func newModelsProject(t *testing.T, config, dotenv string) modelsProject {
	t.Helper()
	dir := t.TempDir()
	p := modelsProject{files: kernel.Files{Config: filepath.Join(dir, "nexalware.toml"), Env: filepath.Join(dir, ".env"), Base: map[string]string{}}}
	os.WriteFile(p.files.Config, []byte(config), 0o600)
	os.WriteFile(p.files.Env, []byte(dotenv), 0o600)
	return p
}

func (p modelsProject) env(t *testing.T) kernel.Env {
	t.Helper()
	snap, err := kernel.ReadSettings(p.files, []kernel.Module{NewModule()})
	if err != nil {
		t.Fatal(err)
	}
	return kernel.Env{Settings: snap.Section("models"), Getenv: snap.Getenv, Log: slog.New(slog.DiscardHandler), Watch: func(string) {}}
}

func TestModulePicksUpANewKeyOnReload(t *testing.T) {
	p := newModelsProject(t, "", "GROQ_API_KEY=\n")
	m := NewModule()
	if err := m.Start(context.Background(), p.env(t)); err != nil {
		t.Fatal(err)
	}
	defer m.Stop(context.Background())
	if m.Health().State != kernel.Degraded {
		t.Fatalf("health without providers = %+v", m.Health())
	}
	os.WriteFile(p.files.Env, []byte("GROQ_API_KEY=gsk_new\n"), 0o600)
	if err := m.Reload(p.env(t)); err != nil {
		t.Fatal(err)
	}
	if got := m.Service().Router().ProviderNames(); !slices.Equal(got, []string{"groq"}) || m.Health().State != kernel.Ready {
		t.Fatalf("providers = %v health = %+v", got, m.Health())
	}
}

func TestOllamaSupervisorSurvivesUnrelatedReloads(t *testing.T) {
	ollama := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"models":[]}`))
	}))
	defer ollama.Close()
	p := newModelsProject(t, "[models]\ndownload_missing_ollama_models = false\n", "OLLAMA_BASE_URL="+ollama.URL+"/v1\n")
	m := NewModule()
	if err := m.Start(context.Background(), p.env(t)); err != nil {
		t.Fatal(err)
	}
	defer m.Stop(context.Background())
	first := m.ollama["ollama"]
	if first == nil {
		t.Fatal("no supervisor for the ollama provider")
	}

	os.WriteFile(p.files.Env, []byte("OLLAMA_BASE_URL="+ollama.URL+"/v1\nGROQ_API_KEY=gsk\n"), 0o600)
	m.Reload(p.env(t))
	if m.ollama["ollama"] != first {
		t.Fatal("adding another provider restarted the ollama supervisor")
	}
	os.WriteFile(p.files.Config, []byte("[models]\ndownload_missing_ollama_models = true\n"), 0o600)
	m.Reload(p.env(t))
	if m.ollama["ollama"] == first {
		t.Fatal("changing auto-pull kept the old supervisor")
	}
}

func TestBrokenCatalogFailsStartAndKeepsRoutingOnReload(t *testing.T) {
	p := newModelsProject(t, "[models]\ncatalog = \"missing.toml\"\n", "GROQ_API_KEY=gsk\n")
	if err := NewModule().Start(context.Background(), p.env(t)); err == nil || !strings.Contains(err.Error(), "missing.toml") {
		t.Fatalf("start with a missing catalog: %v", err)
	}
	os.WriteFile(p.files.Config, nil, 0o600)
	m := NewModule()
	if err := m.Start(context.Background(), p.env(t)); err != nil {
		t.Fatal(err)
	}
	defer m.Stop(context.Background())
	before := m.Service().Router()
	os.WriteFile(p.files.Config, []byte("[models]\ncatalog = \"missing.toml\"\n"), 0o600)
	if err := m.Reload(p.env(t)); err == nil || m.Service().Router() != before {
		t.Fatalf("a broken reload replaced the routing: %v", err)
	}
}

func TestNamedVoicesAreRead(t *testing.T) {
	cfg, err := resolveFile(t, `
[models.voices.alisa]
use = [
  { voice = "diana", model = "groq/canopylabs/orpheus-v1-english" },
  { voice = "nova" },
]
`, env(nil))
	if err != nil {
		t.Fatal(err)
	}
	want := []VoiceChoice{{Model: "groq/canopylabs/orpheus-v1-english", Voice: "diana"}, {Voice: "nova"}}
	if !slices.Equal(cfg.Voices["alisa"], want) {
		t.Fatalf("voices = %+v", cfg.Voices)
	}
}
