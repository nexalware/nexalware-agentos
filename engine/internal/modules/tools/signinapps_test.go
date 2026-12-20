package tools

import (
	"context"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nexalware/nexalware-agentos/engine/internal/kernel"
	"github.com/nexalware/nexalware-agentos/engine/internal/oauth/oauthtest"
)

// sameEngineAgain stops m and starts a new module on the same folder, key and return address, as
// a restart does.
func sameEngineAgain(t *testing.T, m *Module) *Module {
	t.Helper()
	key := m.getenv()(SecretsKeyName)
	address := m.Policy().ReturnAddress
	if err := m.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	again := NewModule()
	again.SetDataDir(m.dataDir)
	settings := &Settings{MCP: MCPSettings{SignInReturnAddress: address}}
	if err := again.Reload(kernel.Env{Settings: settings, Getenv: func(n string) string {
		if n == SecretsKeyName {
			return key
		}
		return ""
	}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = again.Stop(context.Background()) })
	return again
}

func TestEveryUserSignsInThroughOneRegisteredApp(t *testing.T) {
	fake := oauthtest.New(t)
	m, _ := signInModule(t, nil)
	server := MCPServer{Name: "hub", URL: fake.URL, EachUserHasOwnAccount: true}
	var asked atomic.Int32
	for _, user := range []string{"ada", "bo", "cy"} {
		made, err := m.BuildMCP(t.Context(), server, session(t, m, user, person(t, user, &asked)))
		if err != nil {
			t.Fatal(err)
		}
		if got := whoami(t, made); !strings.Contains(got, "signed in as "+user) {
			t.Errorf("%s got %s", user, got)
		}
	}
	if n := fake.Registrations(); n != 1 {
		t.Fatalf("three users registered %d apps; they should share one", n)
	}
	files, _ := filepath.Glob(filepath.Join(m.dataDir, appsFolder, "*.json"))
	if len(files) != 1 {
		t.Fatalf("kept apps: %v", files)
	}
	data, _ := os.ReadFile(files[0])
	if !strings.HasPrefix(string(data), sealPrefix) || strings.Contains(string(data), "app-") {
		t.Errorf("the app was not kept encrypted: %s", data)
	}
	if list, _ := m.ListSignIns(); len(list) != 3 {
		t.Errorf("the kept app shows up as a sign-in: %+v", list)
	}

	restarted := sameEngineAgain(t, m)
	made, err := restarted.BuildMCP(t.Context(), server, session(t, restarted, "dy", person(t, "dy", &asked)))
	if err != nil || !strings.Contains(whoami(t, made), "dy") {
		t.Fatalf("after a restart: %v", err)
	}
	if n := fake.Registrations(); n != 1 {
		t.Errorf("a restarted engine registered again: %d apps", n)
	}

	fake.ForgetApps()
	fake.SendsBackUnknownApps = true
	failed := func(a SignInAsk) error {
		go func() { _, _ = oauthtest.Click(t, a.Link, "ed") }()
		return nil
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if _, err := restarted.BuildMCP(ctx, server, session(t, restarted, "ed", failed)); err == nil || !strings.Contains(err.Error(), "invalid_client") {
		t.Fatalf("a sign-in through a forgotten app: %v", err)
	}
	made, err = restarted.BuildMCP(t.Context(), server, session(t, restarted, "ed", person(t, "ed", &asked)))
	if err != nil || !strings.Contains(whoami(t, made), "ed") {
		t.Fatalf("after the service forgot the app: %v", err)
	}
	if n := fake.Registrations(); n != 2 {
		t.Errorf("after the service forgot the app, %d apps were registered; want one more", n)
	}
}

func TestSignInPageMovesWhenItsPortIsTaken(t *testing.T) {
	if ln, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(firstReturnPort)); err == nil {
		t.Cleanup(func() { ln.Close() })
	}
	fake := oauthtest.New(t)
	m := NewModule()
	m.SetDataDir(t.TempDir())
	vars := map[string]string{SecretsKeyName: NewSecretsKey()}
	if err := m.Reload(kernel.Env{Settings: &Settings{}, Getenv: func(n string) string { return vars[n] }}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Stop(context.Background()) })

	var link atomic.Value
	var asked atomic.Int32
	signIn := person(t, "ada", &asked)
	made, err := m.BuildMCP(t.Context(), MCPServer{Name: "hub", URL: fake.URL}, session(t, m, "", func(a SignInAsk) error {
		link.Store(a.Link)
		return signIn(a)
	}))
	if err != nil || !strings.Contains(whoami(t, made), "ada") {
		t.Fatalf("with port %d taken: %v", firstReturnPort, err)
	}
	u, _ := url.Parse(link.Load().(string))
	back, _ := url.Parse(u.Query().Get("redirect_uri"))
	port, _ := strconv.Atoi(back.Port())
	if back.Hostname() != "127.0.0.1" || back.Path != returnPath || port <= firstReturnPort || port >= firstReturnPort+returnPortTries {
		t.Errorf("came back to %s", back)
	}

	if _, err := m.returnPage(true); err == nil || !strings.Contains(err.Error(), "another program uses that port") {
		t.Errorf("an app registered with port %d must not move: %v", firstReturnPort, err)
	}
}

func TestCheckSaysWhenNobodyCanSignIn(t *testing.T) {
	fake := oauthtest.New(t)
	fake.NoRegistration = true
	m, address := signInModule(t, nil)
	need := &SignInNeeded{Server: MCPServer{Name: "hub", URL: fake.URL}}
	if err := m.CanSignIn(t.Context(), need); err == nil ||
		!strings.Contains(err.Error(), `sign_in_app_id="HUB_APP_ID"`) || !strings.Contains(err.Error(), address) {
		t.Errorf("no registration: %v", err)
	}
	need.Server.SignInAppID, need.Server.SignInAppSecret = "HUB_APP_ID", "HUB_APP_SECRET"
	if err := m.CanSignIn(t.Context(), need); err == nil || !strings.Contains(err.Error(), "HUB_APP_ID") {
		t.Errorf("app named but not in .env: %v", err)
	}
	withApp, _ := signInModule(t, map[string]string{"HUB_APP_ID": "my-app", "HUB_APP_SECRET": "s3cret"})
	if err := withApp.CanSignIn(t.Context(), need); err != nil {
		t.Errorf("app in .env: %v", err)
	}
	fake.NoRegistration = false
	if err := m.CanSignIn(t.Context(), &SignInNeeded{Server: MCPServer{Name: "hub", URL: fake.URL}}); err != nil {
		t.Errorf("a service that lets apps register: %v", err)
	}
}
