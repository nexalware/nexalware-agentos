package driverhost

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	driverv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/driver/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/driverhost/drivertest"
)

var testDriver string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "testdriver-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	testDriver, err = drivertest.Build(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	restartDelays = []time.Duration{50 * time.Millisecond, 100 * time.Millisecond}
	healthEvery = 50 * time.Millisecond
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func start(t *testing.T, secrets map[string]string) *Driver {
	t.Helper()
	d := New(Spec{Name: "acme", Kind: KindModel, Command: []string{testDriver}, Dir: t.TempDir(), Secrets: secrets},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	d.Start()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := d.Stop(ctx); err != nil {
			t.Error(err)
		}
	})
	return d
}

func waitFor(t *testing.T, d *Driver, want State) Status {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if st := d.Status(); st.State == want {
			return st
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("driver never reached %s; last status %+v", want, d.Status())
	return Status{}
}

func say(d *Driver, text string) (string, error) {
	conn := d.Conn()
	if conn == nil {
		return "", fmt.Errorf("driver not ready")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := driverv1.NewModelDriverServiceClient(conn).Complete(ctx, &driverv1.CompleteRequest{
		Model:    "echo",
		Messages: []*driverv1.Message{{Role: driverv1.Role_ROLE_USER, Parts: []*driverv1.Part{{Content: &driverv1.Part_Text{Text: text}}}}},
	})
	return res.GetText(), err
}

func TestDriverGetsOnlyItsSecretsAndTheSocket(t *testing.T) {
	t.Setenv("NEXALWARE_ENGINE_TOKEN", "engine-secret")
	t.Setenv("OPENAI_API_KEY", "sk-not-for-drivers")
	d := start(t, map[string]string{"ACME_API_KEY": "acme"})
	st := waitFor(t, d, Ready)
	if st.Version != "0.0.1" {
		t.Errorf("version = %q", st.Version)
	}
	got, err := say(d, "env")
	if err != nil {
		t.Fatal(err)
	}
	want := "ACME_API_KEY," + SocketEnv
	if runtime.GOOS == "windows" {
		want += ",SYSTEMROOT"
	}
	if got != want {
		t.Errorf("driver environment = %q", got)
	}
}

func TestDriverIsRestartedAfterACrash(t *testing.T) {
	d := start(t, map[string]string{"TESTDRIVER_LABEL": "acme: "})
	waitFor(t, d, Ready)
	changes, stop := d.Watch()
	defer stop()
	if _, err := say(d, "crash"); err == nil {
		t.Fatal("crash returned no error")
	}
	select {
	case <-changes:
	case <-time.After(5 * time.Second):
		t.Fatal("no state change reported after the crash")
	}
	if d.Conn() != nil && d.Status().State != Ready {
		t.Error("connection offered while not ready")
	}
	deadline := time.Now().Add(10 * time.Second)
	for d.Status().Restarts < 1 || d.Status().State != Ready {
		if time.Now().After(deadline) {
			t.Fatalf("not restarted; status %+v", d.Status())
		}
		time.Sleep(10 * time.Millisecond)
	}
	got, err := say(d, "hello")
	if err != nil || got != "acme: hello" {
		t.Fatalf("after restart: %q, %v", got, err)
	}
}

func TestDriverWithAnotherProtocolIsNotRestarted(t *testing.T) {
	d := start(t, map[string]string{"TESTDRIVER_PROTOCOL": "v9"})
	st := waitFor(t, d, Failed)
	if !strings.Contains(st.Reason, `"v9"`) {
		t.Errorf("reason = %q", st.Reason)
	}
	time.Sleep(200 * time.Millisecond)
	if st := d.Status(); st.State != Failed || st.Restarts != 0 {
		t.Errorf("status after mismatch = %+v", st)
	}
}

func TestDriverOfAnotherKindIsRefused(t *testing.T) {
	d := start(t, map[string]string{"TESTDRIVER_KIND": "unspecified"})
	st := waitFor(t, d, Failed)
	if !strings.Contains(st.Reason, "kind") {
		t.Errorf("reason = %q", st.Reason)
	}
}

func TestMissingProgramIsRetried(t *testing.T) {
	d := New(Spec{Name: "ghost", Kind: KindModel, Command: []string{"/no/such/driver"}, Dir: t.TempDir()},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	d.Start()
	defer d.Stop(context.Background())
	deadline := time.Now().Add(5 * time.Second)
	for d.Status().Restarts < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("not retried; status %+v", d.Status())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if st := d.Status(); st.State == Ready || !strings.Contains(st.Reason, "cannot start driver") {
		t.Errorf("status = %+v", st)
	}
}

func TestFingerprintChangesWithSecrets(t *testing.T) {
	a := Spec{Name: "acme", Kind: KindModel, Command: []string{"x"}, Secrets: map[string]string{"K": "1"}}
	b := a
	b.Secrets = map[string]string{"K": "2"}
	if a.Fingerprint() == b.Fingerprint() {
		t.Error("a changed secret kept the fingerprint")
	}
	if len(a.Fingerprint()) != 64 {
		t.Error("fingerprint is not a sha256 hash")
	}
}
