package oauth_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nexalware/nexalware-agentos/engine/internal/oauth"
	"github.com/nexalware/nexalware-agentos/engine/internal/oauth/oauthtest"
)

// landing is the page the browser comes back to; it hands over the code and state it got.
func landing(t *testing.T) (string, chan [2]string) {
	t.Helper()
	got := make(chan [2]string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got <- [2]string{r.URL.Query().Get("code"), r.URL.Query().Get("state")}
		_, _ = w.Write([]byte("signed in"))
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/back", got
}

func TestSigningInFromChallengeToRenewal(t *testing.T) {
	fake := oauthtest.New(t)
	hc := http.DefaultClient
	resp, err := http.Post(fake.URL, "application/json", strings.NewReader(`{}`))
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("the server let a request in without a sign-in: %v", err)
	}
	found, err := oauth.Discover(t.Context(), hc, fake.URL, resp.Header.Get("WWW-Authenticate"))
	if err != nil || found.Resource != fake.URL || found.Scope != "repo read" || found.Service.RegistrationEndpoint == "" {
		t.Fatalf("found %+v, %v", found, err)
	}
	redirect, back := landing(t)
	app, err := oauth.Register(t.Context(), hc, found.Service, redirect)
	if err != nil || app.ID == "" {
		t.Fatalf("register: %+v, %v", app, err)
	}
	_, challenge := oauth.PKCE()
	state := oauth.Random(32)
	if _, err := oauthtest.Click(t, oauth.Link(found, app, redirect, state, challenge), "ada"); err != nil {
		t.Fatal(err)
	}
	came := <-back
	if came[1] != state {
		t.Fatalf("state %q came back as %q", state, came[1])
	}
	if _, err := oauth.Exchange(t.Context(), hc, found, app, came[0], "wrong-verifier", redirect); err == nil {
		t.Fatal("a wrong PKCE verifier got tokens")
	}
	verifier, challenge := oauth.PKCE()
	oauthtest.Click(t, oauth.Link(found, app, redirect, state, challenge), "ada")
	came = <-back
	token, err := oauth.Exchange(t.Context(), hc, found, app, came[0], verifier, redirect)
	if err != nil || token.Access == "" || token.Refresh == "" || time.Until(token.Expires) < 50*time.Minute {
		t.Fatalf("token %+v, %v", token, err)
	}
	renewed, err := oauth.Renew(t.Context(), hc, found, app, token.Refresh)
	if err != nil || renewed.Access == token.Access {
		t.Fatalf("renewed %+v, %v", renewed, err)
	}
	if _, err := oauth.Renew(t.Context(), hc, found, app, token.Refresh); err == nil || !strings.Contains(err.Error(), "invalid_grant") {
		t.Errorf("an old refresh token worked again: %v", err)
	}
}

func TestAppsWithASecretAndServicesThatSayNo(t *testing.T) {
	fake := oauthtest.New(t)
	fake.NoRegistration = true
	fake.AddApp("my-app", "s3cret")
	resp, _ := http.Post(fake.URL, "application/json", strings.NewReader(`{}`))
	found, err := oauth.Discover(t.Context(), http.DefaultClient, fake.URL, resp.Header.Get("WWW-Authenticate"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := oauth.Register(t.Context(), http.DefaultClient, found.Service, "http://127.0.0.1/back"); err == nil {
		t.Error("registered with a service that does not allow it")
	}
	redirect, back := landing(t)
	verifier, challenge := oauth.PKCE()
	oauthtest.Click(t, oauth.Link(found, oauth.App{ID: "my-app"}, redirect, "s", challenge), "bo")
	came := <-back
	if _, err := oauth.Exchange(t.Context(), http.DefaultClient, found, oauth.App{ID: "my-app", Secret: "wrong"}, came[0], verifier, redirect); err == nil {
		t.Error("a wrong app secret got tokens")
	}
	oauthtest.Click(t, oauth.Link(found, oauth.App{ID: "my-app"}, redirect, "s", challenge), "bo")
	came = <-back
	if _, err := oauth.Exchange(t.Context(), http.DefaultClient, found, oauth.App{ID: "my-app", Secret: "s3cret"}, came[0], verifier, redirect); err != nil {
		t.Errorf("the app's secret: %v", err)
	}
}

func TestChallengesAndAddresses(t *testing.T) {
	got := oauth.Challenge(`Bearer error="invalid_token", resource_metadata="https://a.example/x", scope="a b"`)
	if got["resource_metadata"] != "https://a.example/x" || got["scope"] != "a b" || got["error"] != "invalid_token" {
		t.Errorf("challenge = %v", got)
	}
	if len(oauth.Challenge(`Basic realm="x"`)) != 0 {
		t.Error("a Basic challenge was read as Bearer")
	}
	for address, ok := range map[string]bool{"https://a.example/mcp": true, "http://127.0.0.1:9/mcp": true, "http://a.example/mcp": false, "ftp://a": false} {
		if _, err := oauth.CheckURL(address); (err == nil) != ok {
			t.Errorf("%s: %v", address, err)
		}
	}
	if r, _ := oauth.Resource("HTTPS://MCP.Example.com/Mcp#x"); r != "https://mcp.example.com/Mcp" {
		t.Errorf("resource = %s", r)
	}
}
