package actions

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/kernel"
	"github.com/nexalware/nexalware-agentos/engine/internal/storage"
)

// logs returns a SQLite log always, and a Postgres one when NEXALWARE_TEST_POSTGRES_URL is set.
func logs(t *testing.T) map[string]*Log {
	t.Helper()
	cfgs := map[string]storage.Config{"sqlite": {Kind: storage.SQLite, Path: filepath.Join(t.TempDir(), "a.db")}}
	if url := os.Getenv("NEXALWARE_TEST_POSTGRES_URL"); url != "" {
		cfgs["postgres"] = storage.Config{Kind: storage.Postgres, URL: url}
	}
	all := map[string]*Log{}
	for name, cfg := range cfgs {
		db, err := storage.Open(t.Context(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := prepare(t.Context(), db); err != nil {
			t.Fatal(err)
		}
		if _, err := db.SQL.Exec(`DELETE FROM agentos_actions`); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		all[name] = &Log{db: db, now: time.Now}
	}
	return all
}

func payment(id string, created time.Time) Action {
	amount := 5000.0
	return Action{
		ID: id, RunID: "run_1", Agent: "bank", Tool: "send_money", Arguments: `{"to":"Ada","amount":5000}`,
		ArgumentsHash: "abc", Effects: []string{"money"}, Amount: &amount, User: "u1", Thread: "t1",
		IdempotencyKey: "key-" + id, Status: AwaitingApproval, CreatedMS: created.UnixMilli(),
	}
}

func TestEachStepIsWrittenOnce(t *testing.T) {
	for name, l := range logs(t) {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			if err := l.Create(ctx, payment("act_1", time.Now())); err != nil {
				t.Fatal(err)
			}
			moved, err := l.Move(ctx, "act_1", []Status{AwaitingApproval}, Change{Status: Running, Approver: "ops@bank"})
			if err != nil || !moved {
				t.Fatalf("approve: %v %v", moved, err)
			}
			if again, _ := l.Move(ctx, "act_1", []Status{AwaitingApproval}, Change{Status: Running}); again {
				t.Fatal("the same approval was used twice")
			}
			if moved, _ := l.Move(ctx, "act_1", []Status{Running}, Change{Status: Done, Output: `"tx-8812"`}); !moved {
				t.Fatal("the result was not recorded")
			}
			if late, _ := l.Move(ctx, "act_1", []Status{Running}, Change{Status: Unknown}); late {
				t.Fatal("a finished action changed")
			}
			a, err := l.Get(ctx, "act_1")
			if err != nil || a.Status != Done || a.Output != `"tx-8812"` || a.Approver != "ops@bank" || a.StartedMS == 0 ||
				a.DecidedMS == 0 || a.FinishedMS == 0 || *a.Amount != 5000 || a.Effects[0] != "money" {
				t.Fatalf("action = %+v, err = %v", a, err)
			}
		})
	}
}

func TestUnknownActionsAreResolvedOnceWithWhoAndWhy(t *testing.T) {
	for name, l := range logs(t) {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			a := payment("act_2", time.Now())
			a.Status = Unknown
			if err := l.Create(ctx, a); err != nil {
				t.Fatal(err)
			}

			got, err := l.Resolve(ctx, "act_2", Done, "bank shows transfer 8812", "dare", "", "")

			if err != nil || got.Status != Done || !got.Resolved || got.ResolvedBy != "dare" || got.ResolutionNote != "bank shows transfer 8812" {
				t.Fatalf("resolved = %+v, err = %v", got, err)
			}
			if _, err := l.Resolve(ctx, "act_2", Failed, "changed my mind", "eve", "", ""); !errors.Is(err, ErrSettled) {
				t.Fatalf("a resolution was overwritten: %v", err)
			}
			if _, err := l.Resolve(ctx, "missing", Done, "", "dare", "", ""); !errors.Is(err, ErrNotFound) {
				t.Fatalf("err = %v", err)
			}
			done := payment("act_3", time.Now())
			done.Status = Done
			if err := l.Create(ctx, done); err != nil {
				t.Fatal(err)
			}
			if _, err := l.Resolve(ctx, "act_3", Failed, "", "eve", "", ""); !errors.Is(err, ErrSettled) {
				t.Fatalf("a done action was changed: %v", err)
			}
		})
	}
}

func TestSweepClosesWhatAStoppedEngineLeftOpen(t *testing.T) {
	for name, l := range logs(t) {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			old := time.Now().Add(-2 * time.Hour)
			running := payment("act_run", old)
			running.Status, running.StartedMS = Running, old.UnixMilli()
			fresh := payment("act_fresh", time.Now())
			fresh.Status, fresh.StartedMS = Running, time.Now().UnixMilli()
			for _, a := range []Action{running, payment("act_wait", old), fresh} {
				if err := l.Create(ctx, a); err != nil {
					t.Fatal(err)
				}
			}

			if err := l.Sweep(ctx); err != nil {
				t.Fatal(err)
			}

			want := map[string]Status{"act_run": Unknown, "act_wait": Expired, "act_fresh": Running}
			for id, status := range want {
				if a, _ := l.Get(ctx, id); a.Status != status {
					t.Errorf("%s = %s, want %s", id, a.Status, status)
				}
			}
			list, err := l.List(ctx, Filter{Limit: 10})
			if err != nil || len(list) != 3 || list[0].ID != "act_run" {
				t.Fatalf("unknown actions are not listed first: %v, %v", list, err)
			}
		})
	}
}

func TestListFilters(t *testing.T) {
	for name, l := range logs(t) {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			base := time.Now().Add(-time.Hour)
			for i := range 6 {
				a := payment(fmt.Sprint("act_", i), base.Add(time.Duration(i)*time.Minute))
				if i%2 == 0 {
					a.User, a.Status = "u2", Done
				}
				if err := l.Create(ctx, a); err != nil {
					t.Fatal(err)
				}
			}
			got, _ := l.List(ctx, Filter{User: "u2", Statuses: []Status{Done}, Limit: 2})
			if len(got) != 2 || got[0].ID != "act_4" || got[1].ID != "act_2" {
				t.Fatalf("got %v", got)
			}
			older, _ := l.List(ctx, Filter{User: "u2", Limit: 10, BeforeMS: got[1].CreatedMS})
			if len(older) != 1 || older[0].ID != "act_0" {
				t.Fatalf("paging back got %v", older)
			}
		})
	}
}

func TestConcurrentStepsNeverDoubleMove(t *testing.T) {
	for name, l := range logs(t) {
		t.Run(name, func(t *testing.T) {
			if err := l.Create(t.Context(), payment("act_race", time.Now())); err != nil {
				t.Fatal(err)
			}
			var wg sync.WaitGroup
			var mu sync.Mutex
			wins := 0
			for range 20 {
				wg.Go(func() {
					moved, err := l.Move(context.Background(), "act_race", []Status{AwaitingApproval}, Change{Status: Running})
					if err != nil {
						t.Error(err)
					}
					if moved {
						mu.Lock()
						wins++
						mu.Unlock()
					}
				})
			}
			wg.Wait()
			if wins != 1 {
				t.Fatalf("%d approvals went through, want 1", wins)
			}
		})
	}
}

func TestTheLogCannotBeTurnedOff(t *testing.T) {
	m := NewModule()
	if err := m.Start(t.Context(), kernel.Env{Settings: &Settings{Store: "none"}}); err == nil {
		t.Fatal("store = none was accepted")
	}
}

func TestRPCs(t *testing.T) {
	m := NewModule()
	if err := m.Start(t.Context(), kernel.Env{Settings: &Settings{Path: filepath.Join(t.TempDir(), "a.db")}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Stop(context.Background()) })
	l, release, err := m.Use(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	a := payment("act_rpc", time.Now())
	a.Status = Unknown
	if err := l.Create(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	release()
	s := &rpc{module: m}

	listed, err := s.ListActions(t.Context(), &agentosv1.ListActionsRequest{Statuses: []agentosv1.ActionStatus{agentosv1.ActionStatus_ACTION_STATUS_UNKNOWN}})
	if err != nil || len(listed.GetActions()) != 1 || listed.GetActions()[0].GetIdempotencyKey() != "key-act_rpc" {
		t.Fatalf("list = %v, err = %v", listed, err)
	}
	if _, err := s.ResolveAction(t.Context(), &agentosv1.ResolveActionRequest{ActionId: "act_rpc", Outcome: agentosv1.ActionStatus_ACTION_STATUS_DONE}); err == nil {
		t.Fatal("a resolution without who was accepted")
	}
	got, err := s.ResolveAction(t.Context(), &agentosv1.ResolveActionRequest{
		ActionId: "act_rpc", Outcome: agentosv1.ActionStatus_ACTION_STATUS_DONE, ResolvedBy: "dare", Note: "bank: tx 8812",
	})
	if err != nil || got.GetStatus() != agentosv1.ActionStatus_ACTION_STATUS_DONE || !got.GetResolved() {
		t.Fatalf("resolve = %v, err = %v", got, err)
	}
	if one, err := s.GetAction(t.Context(), &agentosv1.GetActionRequest{ActionId: "act_rpc"}); err != nil || one.GetResolutionNote() != "bank: tx 8812" ||
		one.GetEffects()[0] != agentosv1.Effect_EFFECT_MONEY {
		t.Fatalf("get = %v, err = %v", one, err)
	}
}
