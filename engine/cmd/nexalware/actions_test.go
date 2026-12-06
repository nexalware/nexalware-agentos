package main

import (
	"bytes"
	"strings"
	"testing"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
)

func TestResolveSaysWhatIsMissing(t *testing.T) {
	cases := map[string][]string{
		"exactly one of -done or -failed": {"act_1", "-note", "x"},
		"how you know":                    {"act_1", "-done"},
		"who checked":                     {"act_1", "-failed", "-note", "x", "-by", " "},
	}
	for want, args := range cases {
		err := resolveAction(args, &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("resolve %v: got %v, want an error saying %q", args, err, want)
		}
	}
}

func TestShowExplainsAnUnknownAction(t *testing.T) {
	amount := 120.0
	var out bytes.Buffer
	printAction(&out, &agentosv1.Action{
		ActionId: "act_1", Status: agentosv1.ActionStatus_ACTION_STATUS_UNKNOWN, Tool: "send_money",
		ArgumentsJson: `{"to":"Ada","amount":120}`, Amount: &amount, IdempotencyKey: "key-9",
		Effects: []agentosv1.Effect{agentosv1.Effect_EFFECT_MONEY}, CreatedMs: 1,
	})
	for _, want := range []string{"unknown", "send_money", "120", "money", "key-9", "may or may not have happened", "actions resolve act_1"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("show output lacks %q:\n%s", want, out.String())
		}
	}
}

func TestStatusNamesRoundTrip(t *testing.T) {
	for value, name := range statusNames {
		if got, ok := statusValue(strings.ToUpper(name)); !ok || got != value {
			t.Errorf("status %q: got %v %v", name, got, ok)
		}
	}
	if _, ok := statusValue("lost"); ok {
		t.Error("an unknown status name was accepted")
	}
	if id, rest := splitID([]string{"act_1", "-done"}); id != "act_1" || len(rest) != 1 {
		t.Errorf("splitID: %q %v", id, rest)
	}
}
