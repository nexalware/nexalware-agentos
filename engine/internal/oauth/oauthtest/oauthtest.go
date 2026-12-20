// Package oauthtest is a fake MCP server on the internet with its own sign-in service, for tests:
// following its sign-in link signs in at once, as if the person clicked "Allow".
package oauthtest

import (
	"cmp"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/nexalware/nexalware-agentos/engine/internal/oauth"
)

// Server is the fake server and its sign-in service.
//
// Fields:
//
//	URL: The MCP server's address.
//	NoRegistration: The service does not let apps register themselves.
//	Lifetime: Seconds an access token lasts; 0 means an hour.
//	ResourceAtRoot: The server's metadata names the whole site as its resource, as Slack's does.
//	SendsIssuer: The service sends iss back with the browser (RFC 9207); ForgedIssuer sends a wrong one.
//	TokenType: The token_type answered; empty means Bearer.
//	SendsBackUnknownApps: An unknown app's sign-in goes back to the app with invalid_client, as some
//	services do, instead of stopping on the service's own error page.
type Server struct {
	URL                  string
	NoRegistration       bool
	SendsBackUnknownApps bool
	Lifetime             int
	ResourceAtRoot       bool
	SendsIssuer          bool
	ForgedIssuer         bool
	TokenType            string

	mu        sync.Mutex
	srv       *httptest.Server
	codes     map[string]grant
	access    map[string]string
	refresh   map[string]string
	clients   map[string]string
	issued    int
	renewed   int
	lastScope string
	registers int
}

// grant is a code waiting to be swapped for tokens.
type grant struct {
	client, challenge, redirect, resource, user string
}

// New starts the fake; it stops when the test ends.
func New(t *testing.T) *Server {
	t.Helper()
	s := &Server{codes: map[string]grant{}, access: map[string]string{}, refresh: map[string]string{}, clients: map[string]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", s.mcp)
	mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", s.resource)
	mux.HandleFunc("/.well-known/oauth-authorization-server/auth", s.metadata)
	mux.HandleFunc("/auth/register", s.register)
	mux.HandleFunc("/auth/authorize", s.authorize)
	mux.HandleFunc("/auth/token", s.token)
	s.srv = httptest.NewServer(mux)
	t.Cleanup(s.srv.Close)
	s.URL = s.srv.URL + "/mcp"
	return s
}

// AddApp registers an app by hand, as a developer does with services that do not let apps register.
func (s *Server) AddApp(id, secret string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clients[id] = secret
}

// Registrations returns how many apps registered themselves.
func (s *Server) Registrations() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.registers
}

// ForgetApps forgets every app that registered itself, as a service does when it cleans up.
func (s *Server) ForgetApps() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, secret := range s.clients {
		if secret == "" {
			delete(s.clients, id)
		}
	}
}

// Counts returns how many tokens were issued and how many renewed.
func (s *Server) Counts() (issued, renewed int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.issued, s.renewed
}

// Expire makes every access token stop working, as when they expire.
func (s *Server) Expire() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.access = map[string]string{}
}

// Scope is the scope the last sign-in asked for.
func (s *Server) Scope() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastScope
}

// Click follows a sign-in link as the person's browser would, signing in as user, and returns the
// body of the page the browser ends on.
func Click(t *testing.T, link, user string) (string, error) {
	t.Helper()
	u, err := url.Parse(link)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("login", user)
	u.RawQuery = q.Encode()
	resp, err := http.Get(u.String())
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var body strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		body.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return body.String(), nil
}

// mcp is the server: every request needs a valid token; whoami says who signed in.
func (s *Server) mcp(w http.ResponseWriter, r *http.Request) {
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	s.mu.Lock()
	user, ok := s.access[token]
	s.mu.Unlock()
	if !ok {
		w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+s.srv.URL+`/.well-known/oauth-protected-resource/mcp", scope="repo read"`)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if len(req.ID) == 0 {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	var result any = map[string]any{}
	switch req.Method {
	case "initialize":
		result = map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "hub"}}
	case "tools/list":
		result = map[string]any{"tools": []map[string]any{{"name": "whoami", "description": "Who is signed in.", "inputSchema": map[string]any{"type": "object"}}}}
	case "tools/call":
		result = map[string]any{"content": []map[string]any{{"type": "text", "text": "signed in as " + user}}}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
}

// resource is the server's protected resource metadata.
func (s *Server) resource(w http.ResponseWriter, _ *http.Request) {
	resource := s.URL
	if s.ResourceAtRoot {
		resource = s.srv.URL
	}
	writeJSON(w, map[string]any{"resource": resource, "authorization_servers": []string{s.srv.URL + "/auth"}})
}

// metadata is the sign-in service's metadata.
func (s *Server) metadata(w http.ResponseWriter, _ *http.Request) {
	md := map[string]any{"issuer": s.srv.URL + "/auth", "authorization_endpoint": s.srv.URL + "/auth/authorize",
		"token_endpoint": s.srv.URL + "/auth/token", "code_challenge_methods_supported": []string{"S256"}}
	if !s.NoRegistration {
		md["registration_endpoint"] = s.srv.URL + "/auth/register"
	}
	if s.SendsIssuer {
		md["authorization_response_iss_parameter_supported"] = true
	}
	writeJSON(w, md)
}

// register lets apps register themselves.
func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RedirectURIs []string `json:"redirect_uris"`
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.RedirectURIs) != 1 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	id := "app-" + random()
	s.clients[id] = ""
	s.registers++
	s.mu.Unlock()
	w.WriteHeader(http.StatusCreated)
	writeJSON(w, map[string]any{"client_id": id})
}

// authorize signs in at once and sends the browser back with a code.
func (s *Server) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	s.mu.Lock()
	_, known := s.clients[q.Get("client_id")]
	s.mu.Unlock()
	if !known && s.SendsBackUnknownApps && q.Get("redirect_uri") != "" {
		back, _ := url.Parse(q.Get("redirect_uri"))
		bq := back.Query()
		bq.Set("error", "invalid_client")
		bq.Set("state", q.Get("state"))
		back.RawQuery = bq.Encode()
		http.Redirect(w, r, back.String(), http.StatusFound)
		return
	}
	if !known || q.Get("code_challenge_method") != "S256" || q.Get("resource") != s.audience() || q.Get("state") == "" {
		http.Error(w, "bad sign-in request", http.StatusBadRequest)
		return
	}
	code := "code-" + random()
	s.mu.Lock()
	s.codes[code] = grant{client: q.Get("client_id"), challenge: q.Get("code_challenge"), redirect: q.Get("redirect_uri"),
		resource: q.Get("resource"), user: q.Get("login")}
	s.lastScope = q.Get("scope")
	s.mu.Unlock()
	back, _ := url.Parse(q.Get("redirect_uri"))
	bq := back.Query()
	bq.Set("code", code)
	bq.Set("state", q.Get("state"))
	switch {
	case s.ForgedIssuer:
		bq.Set("iss", "https://evil.example")
	case s.SendsIssuer:
		bq.Set("iss", s.srv.URL+"/auth")
	}
	back.RawQuery = bq.Encode()
	http.Redirect(w, r, back.String(), http.StatusFound)
}

// token swaps codes and refresh tokens for tokens, checking PKCE and the app's secret.
func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	if r.ParseForm() != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	id, secret, basic := r.BasicAuth()
	if !basic {
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if want, ok := s.clients[id]; !ok || want != secret {
		w.WriteHeader(http.StatusUnauthorized)
		writeJSON(w, map[string]string{"error": "invalid_client"})
		return
	}
	var user string
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		g, ok := s.codes[r.PostForm.Get("code")]
		delete(s.codes, r.PostForm.Get("code"))
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		if !ok || g.client != id || g.redirect != r.PostForm.Get("redirect_uri") || g.resource != r.PostForm.Get("resource") ||
			base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge {
			w.WriteHeader(http.StatusBadRequest)
			writeJSON(w, map[string]string{"error": "invalid_grant"})
			return
		}
		user = g.user
		s.issued++
	case "refresh_token":
		u, ok := s.refresh[r.PostForm.Get("refresh_token")]
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			writeJSON(w, map[string]string{"error": "invalid_grant"})
			return
		}
		delete(s.refresh, r.PostForm.Get("refresh_token"))
		user = u
		s.renewed++
	default:
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	access, refresh := "at-"+random(), "rt-"+random()
	s.access[access], s.refresh[refresh] = user, user
	lifetime := s.Lifetime
	if lifetime == 0 {
		lifetime = 3600
	}
	writeJSON(w, map[string]any{"access_token": access, "token_type": cmp.Or(s.TokenType, "Bearer"), "expires_in": lifetime, "refresh_token": refresh})
}

// audience is the resource tokens are asked for.
func (s *Server) audience() string {
	if s.ResourceAtRoot {
		return s.srv.URL
	}
	return s.URL
}

// writeJSON writes a JSON answer.
func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// random is a short random text.
func random() string {
	return oauth.Random(9)
}
