package models

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeOllama struct {
	mu        sync.Mutex
	installed []string
	down      bool
	pullFails bool
	pulls     []string
	onPull    func(model string)
	server    *httptest.Server
}

func newFakeOllama(t *testing.T, installed ...string) *fakeOllama {
	t.Helper()
	f := &fakeOllama{installed: installed}
	f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeOllama) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	down, pullFails, onPull := f.down, f.pullFails, f.onPull
	f.mu.Unlock()
	if down {
		http.Error(w, "down", http.StatusServiceUnavailable)
		return
	}
	var body struct {
		Model string `json:"model"`
	}
	json.NewDecoder(r.Body).Decode(&body)
	switch r.URL.Path {
	case "/api/tags":
		f.mu.Lock()
		var models []string
		for _, name := range f.installed {
			models = append(models, fmt.Sprintf(`{"name":%q}`, name))
		}
		f.mu.Unlock()
		fmt.Fprintf(w, `{"models":[%s]}`, strings.Join(models, ","))
	case "/api/pull":
		if onPull != nil {
			onPull(body.Model)
		}
		f.mu.Lock()
		f.pulls = append(f.pulls, body.Model)
		if !pullFails {
			f.installed = append(f.installed, body.Model)
		}
		f.mu.Unlock()
		if pullFails {
			http.Error(w, `{"error":"pull failed"}`, http.StatusInternalServerError)
			return
		}
		fmt.Fprint(w, `{"status":"success"}`)
	case "/api/show":
		fmt.Fprint(w, `{"capabilities":["completion"]}`)
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeOllama) set(change func(f *fakeOllama)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f)
}

func ollamaCatalog() *Catalog {
	return &Catalog{Chat: []ChatModel{
		{Model: "ollama/present", Tier: TierSmall, ContextWindow: 4_096, Inputs: []string{"text"}},
		{Model: "ollama/missing", Tier: TierSmall, ContextWindow: 4_096, Inputs: []string{"text"}},
		{Model: "ollama/eyes", Tier: TierSmall, ContextWindow: 4_096, Inputs: []string{"text", "image"}},
		{Model: "groq/other", Tier: TierSmall, ContextWindow: 4_096, Inputs: []string{"text"}},
	}}
}

func newSupervisor(t *testing.T, f *fakeOllama, autoPull bool) (*OllamaSupervisor, *Health, *bytes.Buffer) {
	t.Helper()
	logs := &bytes.Buffer{}
	log := slog.New(slog.NewJSONHandler(logs, nil))
	health := NewHealth(3, time.Minute, nil, log)
	admin := NewOllamaAdmin(ProviderConfig{Name: "ollama", BaseURL: f.server.URL + "/v1/"}, f.server.Client())
	return NewOllamaSupervisor(admin, ollamaCatalog(), health, autoPull, log), health, logs
}

func held(h *Health, models ...string) bool {
	for _, m := range models {
		if h.SkipReason("ollama", m) != SkipNotReady {
			return false
		}
	}
	return true
}

func TestOllamaSupervisorPullsMissingModelsAndReleasesThem(t *testing.T) {
	f := newFakeOllama(t, "present:latest", "eyes")
	s, health, logs := newSupervisor(t, f, true)
	var heldDuringPull bool
	f.set(func(f *fakeOllama) {
		f.onPull = func(string) { heldDuringPull = held(health, "ollama/missing") }
	})

	if !s.check(context.Background()) {
		t.Fatal("check reported models missing after the pull")
	}
	if !heldDuringPull {
		t.Fatal("the missing model was not skipped while downloading")
	}
	if strings.Join(f.pulls, ",") != "missing" {
		t.Fatalf("pulls = %v", f.pulls)
	}
	for _, m := range []string{"ollama/present", "ollama/missing", "ollama/eyes"} {
		if reason := health.SkipReason("ollama", m); reason != "" {
			t.Fatalf("%s skipped: %s", m, reason)
		}
	}
	if !strings.Contains(logs.String(), "reports no vision") {
		t.Fatal("no warning for a catalog image model ollama says cannot see")
	}
}

func TestOllamaSupervisorHoldsEverythingWhileDown(t *testing.T) {
	f := newFakeOllama(t, "present", "missing", "eyes")
	f.set(func(f *fakeOllama) { f.down = true })
	s, health, logs := newSupervisor(t, f, true)

	for i, want := range []time.Duration{5 * time.Second, 15 * time.Second, 30 * time.Second, time.Minute, time.Minute} {
		if s.check(context.Background()) {
			t.Fatal("check succeeded while ollama was down")
		}
		if got := s.nextDelay(); got != want {
			t.Fatalf("delay after %d failures = %v, want %v", i+1, got, want)
		}
	}
	if !held(health, "ollama/present", "ollama/missing", "ollama/eyes") {
		t.Fatal("models were not skipped while ollama was down")
	}
	if n := strings.Count(logs.String(), "ollama is unreachable"); n != 1 {
		t.Fatalf("outage logged %d times, want once", n)
	}

	f.set(func(f *fakeOllama) { f.down = false })
	if !s.check(context.Background()) || held(health, "ollama/present") || s.nextDelay() != OllamaCheckEvery {
		t.Fatal("models were not released when ollama came back")
	}
	if !strings.Contains(logs.String(), "reachable again") {
		t.Fatal("recovery was not logged")
	}
}

func TestOllamaSupervisorWithoutAutoPullReportsOnce(t *testing.T) {
	f := newFakeOllama(t, "present", "eyes")
	s, health, logs := newSupervisor(t, f, false)
	s.check(context.Background())
	s.check(context.Background())
	if len(f.pulls) != 0 || !held(health, "ollama/missing") || held(health, "ollama/present") {
		t.Fatalf("pulls = %v; missing must be held and present released", f.pulls)
	}
	if n := strings.Count(logs.String(), "not installed"); n != 1 {
		t.Fatalf("missing models logged %d times, want once", n)
	}
	if !strings.Contains(logs.String(), "ollama pull") {
		t.Fatal("the warning does not say how to download the model")
	}
}

func TestOllamaSupervisorRetriesFailedPullsQuietly(t *testing.T) {
	f := newFakeOllama(t, "present", "eyes")
	f.set(func(f *fakeOllama) { f.pullFails = true })
	s, health, logs := newSupervisor(t, f, true)
	s.check(context.Background())
	s.check(context.Background())
	if len(f.pulls) != 2 || !held(health, "ollama/missing") {
		t.Fatalf("pulls = %v; the model must stay skipped and be retried", f.pulls)
	}
	if n := strings.Count(logs.String(), "download failed"); n != 1 {
		t.Fatalf("failed download logged %d times, want once", n)
	}
}

func TestOllamaSupervisorMovesHoldsToANewHealthTracker(t *testing.T) {
	f := newFakeOllama(t, "present", "eyes")
	s, _, _ := newSupervisor(t, f, false)
	s.check(context.Background())
	fresh := NewHealth(3, time.Minute, nil, slog.New(slog.DiscardHandler))
	s.SetHealth(fresh)
	if !held(fresh, "ollama/missing") || held(fresh, "ollama/present") {
		t.Fatal("the new health tracker does not skip the missing model")
	}
}

func TestOllamaModelsAndAdminRoot(t *testing.T) {
	catalog := ollamaCatalog()
	catalog.Chat = append(catalog.Chat, ChatModel{Model: "ollama/eyes", Tier: TierStandard, ContextWindow: 4_096, Inputs: []string{"text", "image"}})
	catalog.Transcription = []AudioModel{{Model: "ollama/ears"}}
	if got := strings.Join(OllamaModels(catalog, "ollama"), ","); got != "present,missing,eyes,ears" {
		t.Fatalf("models = %s", got)
	}
	admin := NewOllamaAdmin(ProviderConfig{Name: "ollama", BaseURL: "http://127.0.0.1:11434/v1/"}, http.DefaultClient)
	if admin.root != "http://127.0.0.1:11434" {
		t.Fatalf("root = %s", admin.root)
	}
}

func TestOllamaSupervisorStopsWithItsContext(t *testing.T) {
	f := newFakeOllama(t, "present", "missing", "eyes")
	s, _, _ := newSupervisor(t, f, true)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		s.Run(ctx)
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("supervisor kept running after its context ended")
	}
}

func TestOllamaPullReportsProgressAndErrors(t *testing.T) {
	reply := `{"status":"pulling manifest"}` + "\n" +
		`{"status":"pulling 7a3f","total":1000,"completed":400}` + "\n" +
		`{"status":"success"}` + "\n"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, reply)
	}))
	defer server.Close()
	admin := NewOllamaAdmin(ProviderConfig{Name: "ollama", BaseURL: server.URL + "/v1"}, server.Client())

	var steps []PullProgress
	if err := admin.PullWithProgress(context.Background(), "m", func(p PullProgress) { steps = append(steps, p) }); err != nil {
		t.Fatal(err)
	}
	if len(steps) != 3 || steps[1].Completed != 400 || steps[1].Total != 1000 {
		t.Fatalf("steps = %+v", steps)
	}
	reply = `{"status":"pulling manifest"}` + "\n" + `{"error":"pull model manifest: file does not exist"}` + "\n"
	err := admin.PullWithProgress(context.Background(), "m", func(PullProgress) {})
	assertCode(t, err, CodeRejected)
	if !strings.Contains(err.Error(), "file does not exist") {
		t.Fatalf("error = %v", err)
	}
}

func TestOllamaSupervisorChecksSoonerWhileModelsAreMissing(t *testing.T) {
	f := newFakeOllama(t, "present", "eyes")
	s, _, _ := newSupervisor(t, f, false)
	s.check(context.Background())
	if s.nextDelay() != ollamaMissingEvery {
		t.Fatalf("delay with a missing model = %v", s.nextDelay())
	}
	f.set(func(f *fakeOllama) { f.installed = append(f.installed, "missing") })
	s.check(context.Background())
	if s.nextDelay() != OllamaCheckEvery {
		t.Fatalf("delay with every model installed = %v", s.nextDelay())
	}
}
