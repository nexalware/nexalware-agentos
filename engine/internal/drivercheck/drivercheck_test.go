package drivercheck

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/nexalware/nexalware-agentos/engine/internal/driverhost/drivertest"
)

func TestHandWrittenDriverIsCheckedHonestly(t *testing.T) {
	path, err := drivertest.Build(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	results, err := Run(context.Background(), Options{Command: []string{path, "x: "}, Dir: t.TempDir(), Out: &out})
	if err == nil {
		t.Fatalf("the test driver accepts any protocol version, but the checks passed:\n%s", out.String())
	}
	got := map[string]Status{}
	for _, r := range results {
		got[r.Name] = r.Status
	}
	want := map[string]Status{
		"start/handshake":                    Pass,
		"handshake/refuses-another-protocol": Fail,
		"models/describe":                    Pass,
		"chat/complete":                      Pass,
		"chat/stream":                        Pass,
		"chat/unknown-model":                 Pass,
		"voice/transcribe":                   Pass,
		"voice/synthesize":                   Skip,
		"lifecycle/exits-when-input-closes":  Pass,
	}
	for name, status := range want {
		if got[name] != status {
			t.Errorf("%s = %s, want %s\n%s", name, got[name], status, out.String())
		}
	}
}

func TestMissingDriverFailsToStart(t *testing.T) {
	var out bytes.Buffer
	results, err := Run(context.Background(), Options{Command: []string{"/no/such/driver"}, Dir: t.TempDir(), Out: &out})
	if err == nil || results[0].Status != Fail || !strings.Contains(results[0].Detail, "cannot start") {
		t.Errorf("results = %+v, err = %v", results, err)
	}
}
