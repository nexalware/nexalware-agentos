package memory

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/kernel"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
	"github.com/nexalware/nexalware-agentos/engine/internal/storage"
)

func user(text string) models.Message {
	return models.Message{Role: models.RoleUser, Parts: []models.Part{{Text: text}}}
}

func assistant(text string) models.Message {
	return models.Message{Role: models.RoleAssistant, Parts: []models.Part{{Text: text}}}
}

func turnWithTool(question string) []models.Message {
	return []models.Message{
		user(question),
		{Role: models.RoleAssistant, Parts: []models.Part{{Text: "Let me check."}}, ToolCalls: []models.ToolCall{{ID: "c1", Name: "weather", Arguments: `{"city":"Lagos"}`}}},
		{Role: models.RoleTool, Parts: []models.Part{{Text: `"31C"`}}, ToolCallID: "c1"},
		assistant("It is 31C."),
	}
}

func openStore(t *testing.T, cfg storage.Config, keep int) *Store {
	t.Helper()
	db, err := storage.Open(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := prepare(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return &Store{db: db, keep: keep}
}

func sqliteStore(t *testing.T, keep int) *Store {
	t.Helper()
	return openStore(t, storage.Config{Kind: storage.SQLite, Path: filepath.Join(t.TempDir(), "sub", "agentos.db")}, keep)
}

// stores returns SQLite always, and Postgres when NEXALWARE_TEST_POSTGRES_URL is set.
func stores(t *testing.T, keep int) map[string]*Store {
	t.Helper()
	all := map[string]*Store{"sqlite": sqliteStore(t, keep)}
	if url := os.Getenv("NEXALWARE_TEST_POSTGRES_URL"); url != "" {
		s := openStore(t, storage.Config{Kind: storage.Postgres, URL: url}, keep)
		if _, err := s.db.SQL.Exec(`DELETE FROM agentos_memory`); err != nil {
			t.Fatal(err)
		}
		all["postgres"] = s
	}
	return all
}

func TestSavesAndRecallsWholeTurns(t *testing.T) {
	for name, s := range stores(t, 1000) {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			image := models.Message{Role: models.RoleUser, Parts: []models.Part{{Text: "What is this?"}, {Image: &models.Image{MediaType: "image/png", Data: []byte("png")}}}}
			if err := s.Append(ctx, "a", "t1", turnWithTool("Weather?")); err != nil {
				t.Fatal(err)
			}
			if err := s.Append(ctx, "a", "t1", []models.Message{image, assistant("A cat.")}); err != nil {
				t.Fatal(err)
			}
			if err := s.Append(ctx, "a", "t2", []models.Message{user("other thread")}); err != nil {
				t.Fatal(err)
			}
			if err := s.Append(ctx, "b", "t1", []models.Message{user("other agent")}); err != nil {
				t.Fatal(err)
			}

			got, _, err := s.Load(ctx, "a", "t1")

			if err != nil || len(got) != 6 {
				t.Fatalf("got %d messages, err %v", len(got), err)
			}
			if c := got[1].ToolCalls; len(c) != 1 || c[0].Name != "weather" || c[0].Arguments != `{"city":"Lagos"}` || got[2].ToolCallID != "c1" {
				t.Fatalf("tool turn = %+v", got[1:3])
			}
			if got[4].Text() != "What is this?\n\n"+imageNote {
				t.Fatalf("image message = %q", got[4].Text())
			}
		})
	}
}

func TestKeepsOnlyTheNewestMessagesAndStartsAtTheUser(t *testing.T) {
	for name, s := range stores(t, 10) {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			for i := range 4 {
				if err := s.Append(ctx, "a", "t", turnWithTool(fmt.Sprint("q", i))); err != nil {
					t.Fatal(err)
				}
			}

			got, _, err := s.Load(ctx, "a", "t")

			if err != nil || len(got) != 8 || got[0].Text() != "q2" {
				t.Fatalf("got %d messages starting %q, err %v", len(got), got[0].Text(), err)
			}
		})
	}
}

func TestForgetsOneAgentOrEveryAgent(t *testing.T) {
	for name, s := range stores(t, 1000) {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			for _, agent := range []string{"a", "b"} {
				if err := s.Append(ctx, agent, "t", turnWithTool("q")); err != nil {
					t.Fatal(err)
				}
			}
			if n, err := s.Forget(ctx, "a", "t"); err != nil || n != 4 {
				t.Fatalf("forget a: %d, %v", n, err)
			}
			if got, _, _ := s.Load(ctx, "b", "t"); len(got) != 4 {
				t.Fatalf("b lost its history: %d", len(got))
			}
			if n, err := s.Forget(ctx, "", "t"); err != nil || n != 4 {
				t.Fatalf("forget all: %d, %v", n, err)
			}
		})
	}
}

func TestAPlanIsKeptPerAgentAndForgotten(t *testing.T) {
	for name, s := range stores(t, 1000) {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			for _, plan := range []string{"first", "second"} {
				if err := s.KeepPlan(ctx, "a", "t", []byte(plan)); err != nil {
					t.Fatal(err)
				}
			}
			if got, err := s.Plan(ctx, "a", "t"); err != nil || string(got) != "second" {
				t.Fatalf("plan = %q, %v", got, err)
			}
			if got, err := s.Plan(ctx, "b", "t"); err != nil || got != nil {
				t.Fatalf("another agent sees the plan: %q, %v", got, err)
			}
			if _, err := s.Forget(ctx, "a", "t"); err != nil {
				t.Fatal(err)
			}
			if got, err := s.Plan(ctx, "a", "t"); err != nil || got != nil {
				t.Fatalf("a forgotten thread kept its plan: %q, %v", got, err)
			}
		})
	}
}

func TestRunsOnOneThreadSaveTogether(t *testing.T) {
	for name, s := range stores(t, 1000) {
		t.Run(name, func(t *testing.T) {
			var wg sync.WaitGroup
			errs := make(chan error, 20)
			for i := range 20 {
				wg.Go(func() { errs <- s.Append(context.Background(), "a", "busy", turnWithTool(fmt.Sprint("q", i))) })
			}
			wg.Wait()
			close(errs)
			for err := range errs {
				if err != nil {
					t.Fatal(err)
				}
			}
			if got, _, _ := s.Load(t.Context(), "a", "busy"); len(got) != 80 {
				t.Fatalf("got %d messages", len(got))
			}
		})
	}
}

func TestSQLiteFileIsPrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x", "agentos.db")
	db, err := storage.Open(t.Context(), storage.Config{Kind: storage.SQLite, Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if runtime.GOOS == "windows" {
		t.Skip("Windows keeps the file private through the user's folder permissions, not Unix modes")
	}
	for _, p := range []string{path, filepath.Dir(path)} {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm()&0o077 != 0 {
			t.Fatalf("%s is readable by others: %v", p, info.Mode())
		}
	}
}

func TestFitDropsOldestWholeTurns(t *testing.T) {
	history := append(append(turnWithTool("old question"), turnWithTool("middle")...), turnWithTool("new")...)
	var turn int64
	for _, m := range turnWithTool("new") {
		turn += tokens(m)
	}

	got := Fit(history, turn+1)

	if len(got) != 4 || got[0].Text() != "new" {
		t.Fatalf("kept %d messages starting %q", len(got), got[0].Text())
	}
	if len(Fit(history, 1)) != 0 {
		t.Fatal("a budget smaller than one turn kept a partial turn")
	}
}

func env(dir string, s Settings, vars map[string]string) kernel.Env {
	return kernel.Env{Settings: &s, Getenv: func(k string) string { return vars[k] }}
}

func TestSettingsAreChecked(t *testing.T) {
	cases := map[string]Settings{
		"unknown store":        {Store: "redis"},
		"path for postgres":    {Store: "postgres", Path: "x.db"},
		"postgres without url": {Store: "postgres"},
		"keep too small":       {MaxMessagesPerThread: 5},
	}
	for name, s := range cases {
		t.Run(name, func(t *testing.T) {
			if err := NewModule().Start(t.Context(), env("", s, nil)); err == nil {
				t.Fatal("accepted")
			}
		})
	}
	if err := NewModule().Start(t.Context(), env("", Settings{Store: "postgres", URLEnv: "DB"}, map[string]string{"DB": "postgres://x"})); err != nil {
		t.Fatal(err)
	}
}

func TestStoreOpensOnFirstUseAndSurvivesAReload(t *testing.T) {
	dir := t.TempDir()
	first, second := filepath.Join(dir, "one.db"), filepath.Join(dir, "two.db")
	m := NewModule()
	if err := m.Start(t.Context(), env(dir, Settings{Path: first}, nil)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(first); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the store was created before anything used it")
	}
	old, release, err := m.Use(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if err := m.Reload(env(dir, Settings{Path: second}, nil)); err != nil {
		t.Fatal(err)
	}

	if err := old.Append(t.Context(), "a", "t", []models.Message{user("still open")}); err != nil {
		t.Fatalf("a run lost its store on reload: %v", err)
	}
	release()
	if err := old.Append(t.Context(), "a", "t", []models.Message{user("closed")}); err == nil {
		t.Fatal("the replaced store stayed open")
	}
	fresh, release2, err := m.Use(t.Context())
	if err != nil || fresh == old {
		t.Fatalf("reload did not switch stores: %v", err)
	}
	release2()

	if err := m.Reload(env(dir, Settings{Store: "none"}, nil)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Use(t.Context()); !errors.Is(err, ErrOff) {
		t.Fatalf("err = %v", err)
	}
}

func TestForgetThreadRPC(t *testing.T) {
	m := NewModule()
	if err := m.Start(t.Context(), env("", Settings{Path: filepath.Join(t.TempDir(), "m.db")}, nil)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Stop(context.Background()) })
	store, release, err := m.Use(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Append(t.Context(), "a", "t", turnWithTool("q")); err != nil {
		t.Fatal(err)
	}
	release()
	server := &rpc{module: m}

	res, err := server.ForgetThread(t.Context(), &agentosv1.ForgetThreadRequest{Agent: "a", Thread: "t"})

	if err != nil || res.GetMessagesDeleted() != 4 {
		t.Fatalf("res = %v, err = %v", res, err)
	}
	if _, err := server.ForgetThread(t.Context(), &agentosv1.ForgetThreadRequest{Thread: ""}); err == nil {
		t.Fatal("an empty thread was accepted")
	}
	if _, err := server.ForgetThread(t.Context(), &agentosv1.ForgetThreadRequest{Agent: "bad name", Thread: "t"}); err == nil {
		t.Fatal("a bad agent name was accepted")
	}
}

func TestServicesAreKeptPerThreadAndForgottenWithIt(t *testing.T) {
	for name, s := range stores(t, 1000) {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			if _, known, err := s.Services(ctx, "a", "t"); known || err != nil {
				t.Fatalf("known %v, err %v", known, err)
			}
			for _, names := range [][]string{{"github"}, {"github", "notion"}} {
				if err := s.KeepServices(ctx, "a", "t", names); err != nil {
					t.Fatal(err)
				}
			}
			if got, known, err := s.Services(ctx, "a", "t"); err != nil || !known || len(got) != 2 {
				t.Fatalf("got %v %v %v", got, known, err)
			}
			for _, kept := range []Tools{{Loaded: []string{"b"}}, {Ready: []string{"r"}, Loaded: []string{"b", "a"}}} {
				if err := s.KeepTools(ctx, "a", "t", kept); err != nil {
					t.Fatal(err)
				}
			}
			if got, err := s.Tools(ctx, "a", "t"); err != nil || len(got.Ready) != 1 || len(got.Loaded) != 2 || got.Loaded[0] != "b" {
				t.Fatalf("got %v %v", got, err)
			}
			if got, err := s.Tools(ctx, "b", "t"); err != nil || len(got.Loaded) != 0 {
				t.Fatalf("another agent saw %v %v", got, err)
			}
			if _, known, _ := s.Services(ctx, "b", "t"); known {
				t.Fatal("another agent saw them")
			}
			if _, err := s.Forget(ctx, "", "t"); err != nil {
				t.Fatal(err)
			}
			if _, known, _ := s.Services(ctx, "a", "t"); known {
				t.Fatal("forgetting the thread kept its services")
			}
			if got, _ := s.Tools(ctx, "a", "t"); len(got.Loaded) != 0 {
				t.Fatal("forgetting the thread kept its tools")
			}
		})
	}
}
