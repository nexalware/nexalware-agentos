package agents

import (
	"context"
	"errors"
	"strings"
	"time"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/memory"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
)

// Memory budgets, in estimated tokens.
const (
	unknownModelHistory = 16_000
	saveTimeout         = 10 * time.Second
)

// memoryOffNote tells the developer that the owner turned memory off.
const memoryOffNote = "Memory is turned off on this engine ([memory] store = \"none\" in nexalware.toml), " +
	"so this agent will not remember earlier messages."

// recall loads the thread's history into the run and returns the store to save to, with its release;
// a nil store means nothing will be saved.
func (m *Module) recall(ctx context.Context, r *run, service *models.Service) (*memory.Store, func(), error) {
	nothing := func() {}
	if !r.spec.memory {
		return nil, nothing, nil
	}
	if err := memory.CheckThread(r.labels.Thread); err != nil {
		return nil, nil, err
	}
	if m.memory == nil {
		r.addAdvice(memoryOffNote)
		return nil, nothing, nil
	}
	store, release, err := m.memory.Use(ctx)
	if errors.Is(err, memory.ErrOff) {
		r.addAdvice(memoryOffNote)
		return nil, nothing, nil
	}
	if err != nil {
		return nil, nil, models.Fail(models.CodeMemoryDown, "the memory store cannot be reached, so the agent cannot recall this conversation; try again shortly")
	}
	history, ids, err := store.Load(ctx, r.spec.name, r.labels.Thread)
	if err != nil {
		release()
		r.log.Error("memory load failed", "error", err)
		return nil, nil, models.Fail(models.CodeMemoryDown, "the memory store could not be read, so the agent cannot recall this conversation; try again shortly")
	}
	if r.spec.findTools && len(history) > 0 {
		before, known, err := store.Services(ctx, r.spec.name, r.labels.Thread)
		if err != nil {
			r.log.Warn("the conversation's earlier services could not be read, so none is marked as new", "error", err)
		}
		if known {
			r.markNew(before)
		}
		if r.kept, err = store.Tools(ctx, r.spec.name, r.labels.Thread); err != nil {
			r.log.Warn("the conversation's earlier tools could not be read, so they are found again", "error", err)
		}
	}
	r.recallPlan(ctx, store)
	budget := historyBudget(r.spec.model, service.Router())
	if _, own := r.spec.tools[readOldName]; r.spec.shortenOld && !own {
		history = r.shortenOld(ctx, store, history, ids, budget)
	}
	r.history = memory.Fit(history, budget)
	return store, release, nil
}

// save keeps the finished run in the thread's memory; a failure is logged and the answer still goes out.
func (r *run) save(ctx context.Context, store *memory.Store, done *agentosv1.RunCompleted) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), saveTimeout)
	defer cancel()
	if err := store.Append(ctx, r.spec.name, r.labels.Thread, r.remember(done)); err != nil {
		r.log.Error("memory save failed; this turn will not be remembered", "error", err)
	}
	r.keepServices(ctx, store)
}

// keepServices remembers the run's services, so ones connected later are marked as new, and the tools
// it had, so the next message does not look for them again.
func (r *run) keepServices(ctx context.Context, store *memory.Store) {
	if !r.spec.findTools {
		return
	}
	if err := store.KeepServices(ctx, r.spec.name, r.labels.Thread, r.serviceNames()); err != nil {
		r.log.Warn("the conversation's services could not be kept, so new ones will not be marked", "error", err)
	}
	if err := store.KeepTools(ctx, r.spec.name, r.labels.Thread, memory.Tools{Ready: r.ready, Loaded: r.loaded}); err != nil {
		r.log.Warn("the conversation's tools could not be kept, so they are found again next time", "error", err)
	}
}

// saveStopped keeps a run that stopped before its answer in the thread's memory: the person's
// message, the steps taken and a note of why it stopped, so the person can ask the agent to carry on.
func (r *run) saveStopped(ctx context.Context, store *memory.Store, cause error) {
	if len(r.transcript) <= r.firstNew {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), saveTimeout)
	defer cancel()
	note := "I stopped before finishing this (" + stoppedBecause(cause) + "). The steps above are what I did so far; " +
		"if I am asked to carry on, I continue from there instead of starting again."
	if err := store.Append(ctx, r.spec.name, r.labels.Thread, r.remember(&agentosv1.RunCompleted{Text: note})); err != nil {
		r.log.Error("memory save failed; this stopped turn will not be remembered", "error", err)
	}
	r.keepServices(ctx, store)
}

// stoppedBecause says in a few words why a run stopped early.
func stoppedBecause(cause error) string {
	if errors.Is(cause, context.Canceled) {
		return "it was stopped"
	}
	words := cause.Error()
	if e, ok := models.AsError(cause); ok {
		words = e.Message
	}
	if runes := []rune(words); len(runes) > 200 {
		words = string(runes[:200]) + "…"
	}
	return words
}

// historyBudget is how much history a run may carry: half the context window of the smallest model
// that may answer, leaving the rest for instructions, tools, this run's steps and the reply.
func historyBudget(model string, router *models.Router) int64 {
	catalog := router.Catalog()
	if m, ok := catalog.Lookup(model); ok {
		return m.ContextWindow / 2
	}
	prefix, rest, _ := strings.Cut(model, "/")
	if prefix != models.AliasProvider {
		return unknownModelHistory
	}
	var smallest int64
	for _, m := range catalog.Chat {
		if !router.Pickable(m) || !m.Has(models.FeatureTools) || (model != models.AgentAlias && string(m.Tier) != rest) {
			continue
		}
		if smallest == 0 || m.ContextWindow < smallest {
			smallest = m.ContextWindow
		}
	}
	if smallest == 0 {
		return unknownModelHistory
	}
	return smallest / 2
}

// addAdvice adds one more piece of advice for the developer to the run's first event.
func (r *run) addAdvice(text string) {
	r.advice = strings.TrimSpace(r.advice + " " + text)
}
