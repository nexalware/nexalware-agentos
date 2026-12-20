package tools

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nexalware/nexalware-agentos/engine/internal/kernel"
	"github.com/nexalware/nexalware-agentos/engine/internal/oauth/oauthtest"
)

// freeAddress is a return address on this computer on a port nobody uses.
func freeAddress(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return fmt.Sprintf("http://%s/nexalware/signed-in", ln.Addr())
}

// signInModule is a toolbox whose .env holds a secrets key and env, with its own return page.
func signInModule(t *testing.T, env map[string]string) (*Module, string) {
	t.Helper()
	m := NewModule()
	m.SetDataDir(t.TempDir())
	vars := map[string]string{SecretsKeyName: NewSecretsKey()}
	for k, v := range env {
		vars[k] = v
	}
	address := freeAddress(t)
	settings := &Settings{MCP: MCPSettings{SignInReturnAddress: address}}
	if err := m.Reload(kernel.Env{Settings: settings, Getenv: func(n string) string { return vars[n] }}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Stop(context.Background()) })
	return m, address
}

// person signs in when asked, as user, and counts how often they were asked.
func person(t *testing.T, user string, asked *atomic.Int32) func(SignInAsk) error {
	return func(a SignInAsk) error {
		asked.Add(1)
		if a.Site == "" || !strings.Contains(a.Link, "code_challenge=") {
			t.Errorf("asked with %+v", a)
		}
		go func() {
			if _, err := oauthtest.Click(t, a.Link, user); err != nil {
				t.Errorf("click: %v", err)
			}
		}()
		return nil
	}
}

// session opens a run's session for user, asking person.
func session(t *testing.T, m *Module, user string, ask func(SignInAsk) error) *Session {
	t.Helper()
	s, err := m.Open(t.TempDir(), "worker")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	s.SetUser(user, nil)
	s.SetSignIn(ask)
	return s
}

// whoami calls the fake server's one tool.
func whoami(t *testing.T, made []Tool) string {
	t.Helper()
	got, err := mcpTool(t, made, "hub__whoami").Run(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestSigningInOnceThenUsingAndRenewingIt(t *testing.T) {
	fake := oauthtest.New(t)
	m, _ := signInModule(t, nil)
	server := MCPServer{Name: "hub", URL: fake.URL}
	var asked atomic.Int32
	made, err := m.BuildMCP(t.Context(), server, session(t, m, "", person(t, "ada", &asked)))
	if err != nil {
		t.Fatal(err)
	}
	if got := whoami(t, made); !strings.Contains(got, "signed in as ada") || asked.Load() != 1 || fake.Scope() != "repo read" {
		t.Fatalf("whoami = %s, asked %d, scope %q", got, asked.Load(), fake.Scope())
	}
	files, _ := filepath.Glob(filepath.Join(m.dataDir, signInsFolder, "*.json"))
	data, _ := os.ReadFile(files[0])
	if len(files) != 1 || strings.Contains(string(data), "at-") || !strings.HasPrefix(string(data), sealPrefix) {
		t.Errorf("the sign-in was not kept encrypted: %s", data)
	}
	if info, _ := os.Stat(files[0]); info.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Errorf("the sign-in file is %v", info.Mode())
	}

	m.pool.closeAll()
	var never atomic.Int32
	made, err = m.BuildMCP(t.Context(), server, session(t, m, "", person(t, "ada", &never)))
	if err != nil || never.Load() != 0 || !strings.Contains(whoami(t, made), "ada") {
		t.Fatalf("a kept sign-in was not used: asked %d, %v", never.Load(), err)
	}

	s, _ := m.loadSignIn(fake.URL, "")
	s.Token.Expires = s.Token.Expires.Add(-59 * time.Minute)
	if err := m.saveSignIn(s); err != nil {
		t.Fatal(err)
	}
	fake.Expire()
	if !strings.Contains(whoami(t, made), "ada") {
		t.Error("the call failed after the token expired")
	}
	if _, renewed := fake.Counts(); renewed != 1 {
		t.Errorf("renewed %d times", renewed)
	}

	list, err := m.ListSignIns()
	if err != nil || len(list) != 1 || list[0].Server != "hub" || list[0].Token.Access != "" || list[0].Token.Refresh != "" || list[0].App.ID != "" {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if n, err := m.SignOut("hub", "", false); n != 1 || err != nil {
		t.Fatalf("sign out = %d, %v", n, err)
	}
	var again atomic.Int32
	if _, err := m.BuildMCP(t.Context(), server, session(t, m, "", person(t, "ada", &again))); err != nil || again.Load() != 1 {
		t.Errorf("after signing out: asked %d, %v", again.Load(), err)
	}
}

func TestEachUserSignsInWithTheirOwnAccount(t *testing.T) {
	fake := oauthtest.New(t)
	m, _ := signInModule(t, nil)
	server := MCPServer{Name: "hub", URL: fake.URL, EachUserHasOwnAccount: true}
	var asked atomic.Int32
	for _, user := range []string{"ada", "bo", "ada"} {
		made, err := m.BuildMCP(t.Context(), server, session(t, m, user, person(t, user, &asked)))
		if err != nil {
			t.Fatal(err)
		}
		if got := whoami(t, made); !strings.Contains(got, "signed in as "+user) {
			t.Errorf("%s got %s", user, got)
		}
	}
	if asked.Load() != 2 {
		t.Errorf("asked %d times for two users", asked.Load())
	}
	if _, err := m.BuildMCP(t.Context(), server, session(t, m, "", nil)); err == nil || !strings.Contains(err.Error(), "Labels(user=") {
		t.Errorf("no user: %v", err)
	}
}

func TestSignInProblemsAreExplained(t *testing.T) {
	fake := oauthtest.New(t)
	server := MCPServer{Name: "hub", URL: fake.URL}
	m, address := signInModule(t, nil)
	_, err := m.BuildMCP(t.Context(), server, session(t, m, "", nil))
	var need *SignInNeeded
	if !errors.As(err, &need) || !strings.Contains(err.Error(), "mcp sign-in --url "+fake.URL) {
		t.Errorf("nobody to ask: %v", err)
	}

	refuse := func(a SignInAsk) error {
		go func() {
			resp, err := http.Get(address + "?state=forged&code=x")
			if err == nil {
				resp.Body.Close()
				if resp.StatusCode != http.StatusBadRequest {
					t.Errorf("a forged return got %s", resp.Status)
				}
			}
		}()
		return nil
	}
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	if _, err := m.BuildMCP(ctx, server, session(t, m, "", refuse)); err == nil {
		t.Error("a forged return signed in")
	}

	noKey := NewModule()
	noKey.SetDataDir(t.TempDir())
	_ = noKey.Reload(kernel.Env{Settings: &Settings{}, Getenv: func(string) string { return "" }})
	if _, err := noKey.BuildMCP(t.Context(), server, session(t, noKey, "", func(SignInAsk) error { return nil })); err == nil ||
		!strings.Contains(err.Error(), "nexalware agentos init") {
		t.Errorf("no secrets key: %v", err)
	}

	fake.NoRegistration = true
	if _, err := m.BuildMCP(t.Context(), server, session(t, m, "", func(SignInAsk) error { return nil })); err == nil ||
		!strings.Contains(err.Error(), `sign_in_app_id="HUB_APP_ID"`) || !strings.Contains(err.Error(), address) {
		t.Errorf("no registration: %v", err)
	}
	fake.AddApp("my-app", "s3cret")
	withApp, _ := signInModule(t, map[string]string{"HUB_APP_ID": "my-app", "HUB_APP_SECRET": "s3cret"})
	server.SignInAppID, server.SignInAppSecret = "HUB_APP_ID", "HUB_APP_SECRET"
	var asked atomic.Int32
	made, err := withApp.BuildMCP(t.Context(), server, session(t, withApp, "", person(t, "cy", &asked)))
	if err != nil || !strings.Contains(whoami(t, made), "cy") {
		t.Errorf("with the developer's own app: %v", err)
	}
}

func TestSignInsWorkLikeSlacksAndGitHubs(t *testing.T) {
	fake := oauthtest.New(t)
	fake.NoRegistration, fake.ResourceAtRoot, fake.SendsIssuer, fake.TokenType = true, true, true, "user"
	fake.AddApp("my-app", "s3cret")
	m, _ := signInModule(t, map[string]string{"SLACK_APP_ID": "my-app", "SLACK_APP_SECRET": "s3cret"})
	server := MCPServer{Name: "hub", URL: fake.URL, SignInAppID: "SLACK_APP_ID", SignInAppSecret: "SLACK_APP_SECRET",
		SignInPermissions: []string{"channels:read", "chat:write"}}
	var asked atomic.Int32
	made, err := m.BuildMCP(t.Context(), server, session(t, m, "", person(t, "ada", &asked)))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(whoami(t, made), "ada") || fake.Scope() != "channels:read chat:write" {
		t.Errorf("scope %q", fake.Scope())
	}
	if s, err := m.loadSignIn(fake.URL, ""); err != nil || s == nil || s.Found.Resource != fake.URL {
		t.Errorf("kept under %+v, %v", s, err)
	}

	forged := oauthtest.New(t)
	forged.ForgedIssuer = true
	m2, _ := signInModule(t, nil)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	var never atomic.Int32
	if _, err := m2.BuildMCP(ctx, MCPServer{Name: "hub", URL: forged.URL}, session(t, m2, "", person(t, "ada", &never))); err == nil ||
		!strings.Contains(err.Error(), "did not come from its sign-in service") {
		t.Errorf("a forged iss: %v", err)
	}

	for _, bad := range [][]string{{"repo read"}, {""}, {"a,b"}} {
		if err := (MCPServer{Name: "x", URL: "https://x.example/mcp", SignInPermissions: bad}).check(); err == nil {
			t.Errorf("permissions %q were accepted", bad)
		}
	}
}

func TestSealedSignInsCannotBeSwappedOrChanged(t *testing.T) {
	key := make([]byte, 32)
	sealed, err := seal(key, "a", []byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := unseal(key, "a", sealed); err != nil || string(got) != "secret" {
		t.Fatalf("unseal = %q, %v", got, err)
	}
	if _, err := unseal(key, "b", sealed); err == nil {
		t.Error("a sign-in opened under another server's name")
	}
	other := make([]byte, 32)
	other[0] = 1
	if _, err := unseal(other, "a", sealed); err == nil {
		t.Error("a sign-in opened with another key")
	}
	if _, err := unseal(key, "a", sealed[:len(sealed)-4]+"AAAA"); err == nil {
		t.Error("a changed sign-in opened")
	}
}

func TestWithNoUserTheOwnersSignInIsNeverUsed(t *testing.T) {
	fake := oauthtest.New(t)
	m, _ := signInModule(t, nil)
	var asked atomic.Int32
	shared := MCPServer{Name: "hub", URL: fake.URL}
	if _, err := m.BuildMCP(t.Context(), shared, session(t, m, "", person(t, "owner", &asked))); err != nil {
		t.Fatal(err)
	}
	own := shared
	own.EachUserHasOwnAccount = true
	made, err := m.BuildMCP(t.Context(), own, session(t, m, "", person(t, "owner", &asked)))
	var setup *SetupProblem
	if !errors.As(err, &setup) || len(made) != 0 || asked.Load() != 1 {
		t.Fatalf("made %d tools, asked %d times, %v", len(made), asked.Load(), err)
	}
	for _, fix := range []string{`labels=Labels(user="me")`, `hub.for_user("me")`, "each_user_has_own_account=False"} {
		if !strings.Contains(setup.Details, fix) {
			t.Errorf("the developer is not told about %s: %s", fix, setup.Details)
		}
	}
	if strings.Contains(setup.ForPerson, "_") || strings.Contains(setup.ForPerson, "Labels") {
		t.Errorf("the person is shown code: %s", setup.ForPerson)
	}
}
