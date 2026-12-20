package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"unicode/utf8"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/memory"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
	"github.com/nexalware/nexalware-agentos/engine/internal/tidy"
)

const (
	readOldName     = "read_old_result"
	oldResultBytes  = 30_000
	readOldArgument = `{"type":"object","properties":{` +
		`"id":{"type":"integer","minimum":1,"description":"The result's id, as the shortened result says."},` +
		`"from":{"type":"integer","minimum":0,"description":"Where to read on, in bytes; leave it out to read from the start."}},` +
		`"required":["id"],"additionalProperties":false}`
)

// onlineTools are the built-in tools that do not use this computer.
var onlineTools = []string{"web_fetch", "web_search", "read_site", "clock"}

var readOldDef, readOldTool = readOldDefinition()

// readOldDefinition describes read_old_result and compiles its schema.
func readOldDefinition() (models.ToolDef, tool) {
	def := models.ToolDef{
		Name: readOldName,
		Description: "Reads a tool result from earlier in this conversation in full, when only its start is shown. " +
			"Use it before you answer about such a result, instead of guessing or calling the tool again.",
	}
	schema, raw, err := compileSchema(readOldArgument)
	if err != nil {
		panic(err)
	}
	def.Parameters = raw
	return def, tool{def: def, schema: schema}
}

// shortenOld shortens the old tool results of a long conversation and lets the model read them in full.
func (r *run) shortenOld(ctx context.Context, store *memory.Store, history []models.Message, ids []int64, budget int64) []models.Message {
	before, err := store.ShortenedUpTo(ctx, r.spec.name, r.labels.Thread)
	if err != nil {
		r.log.Warn("what was shortened in this conversation could not be read, so it is sent in full", "error", err)
		return history
	}
	rested, err := store.Rested(ctx, r.spec.name, r.labels.Thread)
	if err != nil {
		r.log.Warn("the time of the conversation's last message could not be read", "error", err)
	}
	short, upTo, count := memory.Shorten(history, ids, before, budget, rested)
	if count == 0 {
		return history
	}
	if upTo != before {
		if err := store.KeepShortenedUpTo(ctx, r.spec.name, r.labels.Thread, upTo); err != nil {
			r.log.Warn("what was shortened in this conversation could not be kept, so it is worked out again next time", "error", err)
		}
		r.log.Info("old tool results of a long conversation are sent short", "results", count)
	}
	r.oldResults = func(ctx context.Context, id int64) (string, bool, error) {
		return store.Result(ctx, r.spec.name, r.labels.Thread, id)
	}
	return short
}

// readsOld reports whether a call is to the engine's read_old_result.
func (r *run) readsOld(name string) bool {
	return name == readOldName && r.oldResults != nil
}

// readOld returns an old tool result from the conversation's memory, a long one in pieces.
func (r *run) readOld(ctx context.Context, c models.ToolCall, arguments string) models.Message {
	var in struct {
		ID   int64 `json:"id"`
		From int   `json:"from"`
	}
	if err := json.Unmarshal([]byte(arguments), &in); err != nil {
		return toolError(c, err.Error())
	}
	text, found, err := r.oldResults(ctx, in.ID)
	if err != nil {
		r.log.Error("an old tool result could not be read", "error", err)
		return toolError(c, "the conversation's memory cannot be read right now; call the original tool again if you need this")
	}
	if !found {
		return toolError(c, fmt.Sprintf("there is no old result with id %d; use an id from a shortened result", in.ID))
	}
	if in.From >= len(text) {
		return toolError(c, fmt.Sprintf("this result has only %d bytes", len(text)))
	}
	for in.From > 0 && !utf8.RuneStart(text[in.From]) {
		in.From--
	}
	if in.From == 0 {
		r.progress(ctx, agentosv1.ProgressKind_PROGRESS_KIND_TOOL_STARTED, c.Name, "Looking back at an earlier result")
	}
	piece := tidy.Cut(text[in.From:], oldResultBytes)
	if end := in.From + len(piece); end < len(text) {
		piece += fmt.Sprintf("\n[There is more. Call read_old_result with id %d and from %d to read on.]", in.ID, end)
	}
	return toolOutput(c, piece)
}
