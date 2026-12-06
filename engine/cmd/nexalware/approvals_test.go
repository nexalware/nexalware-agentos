package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/nexalware/nexalware-agentos/engine/internal/modules/tools"
)

func TestApprovalsCanBeListedAndForgotten(t *testing.T) {
	dir := t.TempDir()
	var out bytes.Buffer
	if err := listApprovals(dir, &out); err != nil || !strings.Contains(out.String(), "No agent") {
		t.Fatalf("empty list = %q, %v", out.String(), err)
	}
	when := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	saved := []tools.Saved{
		{Agent: "editor", Kind: tools.NeedChange, Place: "/v", Words: "change files in ~/Videos", When: when},
		{Agent: "editor", Kind: tools.NeedNetwork, Place: "internet", Words: "let commands use the internet", When: when},
		{Agent: "cleaner", Kind: tools.NeedDelete, Place: "/d", Words: "delete files in ~/Downloads", When: when},
	}
	if err := tools.WriteSaved(dir, saved); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := listApprovals(dir, &out); err != nil || !strings.Contains(out.String(), "2  editor") || !strings.Contains(out.String(), "4 Dec 2026") {
		t.Fatalf("list = %q, %v", out.String(), err)
	}
	out.Reset()
	if err := forgetApproval(dir, "2", &out); err != nil || !strings.Contains(out.String(), "let commands use the internet") {
		t.Fatalf("forget = %q, %v", out.String(), err)
	}
	left, _ := tools.LoadSaved(dir)
	if len(left) != 2 || left[0].Kind != tools.NeedChange || left[1].Agent != "cleaner" {
		t.Errorf("left = %+v", left)
	}
	for _, bad := range []string{"0", "3", "two"} {
		if err := forgetApproval(dir, bad, &out); err == nil {
			t.Errorf("forget %s was accepted", bad)
		}
	}
	if err := forgetApproval(dir, "all", &out); err != nil {
		t.Fatal(err)
	}
	if left, _ := tools.LoadSaved(dir); len(left) != 0 {
		t.Errorf("forget all left %+v", left)
	}
}
