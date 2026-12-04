package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestChangesAreShownAsTheyHappen(t *testing.T) {
	diff, added, removed := textDiff("a\nb\nc\nd\ne\n", "a\nb\nC\nd\ne\nf\n")
	if added != 2 || removed != 1 || !strings.Contains(diff, "     - c") || !strings.Contains(diff, "   3 + C") {
		t.Errorf("diff = %q +%d -%d", diff, added, removed)
	}
	if d, a, r := textDiff("same", "same"); d != "" || a != 0 || r != 0 {
		t.Errorf("no change = %q", d)
	}
	big, _, _ := textDiff("", strings.Repeat("line\n", 100))
	if !strings.Contains(big, "more lines") {
		t.Error("long changes are not shortened")
	}
	dir := t.TempDir()
	s := sessionIn(t, dir)
	var seen []Change
	ctx := WithChanges(context.Background(), func(c Change) { seen = append(seen, c) })
	ctx = Approved(ctx)
	tools := byName(fileTools(s))
	for _, step := range []struct{ tool, args string }{
		{"write_file", `{"path":"notes.md","content":"one\ntwo\n"}`},
		{"edit_file", `{"path":"notes.md","old_text":"two","new_text":"three"}`},
		{"make_folder", `{"path":"docs"}`},
		{"move", `{"from":"notes.md","to":"docs/notes.md"}`},
		{"delete", `{"path":"docs/notes.md"}`},
	} {
		if _, err := tools[step.tool].Run(ctx, json.RawMessage(step.args)); err != nil {
			t.Fatalf("%s: %v", step.tool, err)
		}
	}
	var actions []string
	for _, c := range seen {
		actions = append(actions, c.Action)
	}
	if strings.Join(actions, ",") != "created,edited,made,moved,deleted" {
		t.Fatalf("shown = %v", actions)
	}
	if seen[1].Added != 1 || seen[1].Removed != 1 || !strings.Contains(seen[1].Diff, "+ three") {
		t.Errorf("edit shown as %+v", seen[1])
	}
}
