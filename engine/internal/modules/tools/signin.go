package tools

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nexalware/nexalware-agentos/engine/internal/mcp"
	"github.com/nexalware/nexalware-agentos/engine/internal/oauth"
)

const (
	// SecretsKeyName is the variable in .env holding the key that encrypts sign-ins.
	SecretsKeyName       = "NEXALWARE_SECRETS_KEY"
	defaultReturnAddress = "http://127.0.0.1:47619/nexalware/signed-in"
	returnPath           = "/nexalware/signed-in"
	firstReturnPort      = 47619
	returnPortTries      = 10
	signInWait           = 10 * time.Minute
	renewBefore          = 2 * time.Minute
	signInCallTime       = 30 * time.Second
	signInsFolder        = "sign-ins"
	sealPrefix           = "nxs1:"
	maxPending           = 64
)

// SignIn is one account signed in to one server, kept encrypted in the engine's folder.
//
// Fields:
//
//	Server: The server's name when it was signed in.
//	Account: The user it belongs to; empty for the owner's own account.
//	Found: The server's address and sign-in service.
//	App: The engine as registered with the service.
//	Token: The tokens; never shown or logged.
//	Redirect: The return address the sign-in used, which renewals must not change.
//	SignedIn: When the person signed in.
type SignIn struct {
	Server   string      `json:"server"`
	Account  string      `json:"account,omitempty"`
	Found    oauth.Found `json:"found"`
	App      oauth.App   `json:"app"`
	Token    oauth.Token `json:"token"`
	Redirect string      `json:"redirect"`
	SignedIn time.Time   `json:"signed_in"`
}

// SignInAsk is what the person needs to sign in.
//
// Fields:
//
//	Server: The server's name.
//	Link: Where to sign in.
//	Site: The sign-in page's host, to show people where they are going.
//	User: The user who should sign in; empty for the owner.
type SignInAsk struct {
	Server string
	Link   string
	Site   string
	User   string
}

// SignInNeeded says that a server on the internet needs someone to sign in.
//
// Fields:
//
//	Server: The server.
//	Account: Whose account is needed; empty for the owner's.
//	Challenge: The server's WWW-Authenticate header.
type SignInNeeded struct {
	Server    MCPServer
	Account   string
	Challenge string
}

// Error says how to sign in, in plain words.
func (e *SignInNeeded) Error() string {
	who, whose := "someone", " --shared"
	if e.Account != "" {
		who, whose = "user "+e.Account, " --user "+e.Account
	}
	return fmt.Sprintf("the %q server needs %s to sign in first. Agents ask for it the first time they use it; "+
		"to sign in now, run: nexalware agentos mcp sign-in --url %s%s", e.Server.Name, who, e.Server.URL, whose)
}

// signIns holds sign-ins waiting for the person, and the page the browser comes back to.
//
// Fields:
//
//	pending: Sign-ins waiting for the person, by state.
//	page: The page on this computer the browser comes back to; nil until first needed.
//	renewing: Held while a sign-in's tokens are renewed, by sign-in id, so only one renewal runs.
type signIns struct {
	mu          sync.Mutex
	pending     map[string]*pending
	page        *http.Server
	pageAddr    string
	oldPages    []*http.Server
	renewing    map[string]*sync.Mutex
	registering sync.Mutex
}

// pending is a sign-in waiting for the person.
type pending struct {
	server   MCPServer
	account  string
	found    oauth.Found
	app      oauth.App
	verifier string
	redirect string
	expires  time.Time
	done     chan error
	once     sync.Once
	appFile  string
	reused   bool
}

// end reports the outcome once.
func (p *pending) end(err error) {
	p.once.Do(func() { p.done <- err })
}

// signInHTTP is the HTTP client for sign-in services: limited in time, and never redirected to
// plain http elsewhere.
func signInHTTP() *http.Client {
	return &http.Client{
		Timeout: signInCallTime,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			_, err := oauth.CheckURL(req.URL.String())
			return err
		},
	}
}

// secretsKey returns the key that encrypts sign-ins, or steps to add it.
func (m *Module) secretsKey() ([]byte, error) {
	raw := ""
	if getenv := m.getenv(); getenv != nil {
		raw = strings.TrimSpace(getenv(SecretsKeyName))
	}
	steps := fmt.Errorf("signing in needs %s in .env, which keeps sign-ins encrypted.\n\n"+
		"  1. Run: nexalware agentos init\n"+
		"     It adds the key to .env and changes nothing else\n"+
		"  2. Restart the engine: nexalware agentos engine restart\n"+
		"  3. Run your program again", SecretsKeyName)
	if raw == "" {
		return nil, steps
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if key, err := enc.DecodeString(raw); err == nil && len(key) == 32 {
			return key, nil
		}
	}
	return nil, fmt.Errorf("%s in .env is not a key of 32 bytes in base64; remove the line and run: nexalware agentos init", SecretsKeyName)
}

// KeyFor returns a key for one purpose, made from the secrets key; nil when .env has none.
func (m *Module) KeyFor(purpose string) []byte {
	key, err := m.secretsKey()
	if err != nil {
		return nil
	}
	h := hmac.New(sha256.New, key)
	h.Write([]byte(purpose))
	return h.Sum(nil)
}

// NewSecretsKey makes a new key for .env.
func NewSecretsKey() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.StdEncoding.EncodeToString(b)
}

// signInID names a sign-in's file by its server and account.
func signInID(resource, account string) string {
	sum := sha256.Sum256([]byte(resource + "\x00" + account))
	return hex.EncodeToString(sum[:16])
}

// signInPath is where a sign-in is kept.
func (m *Module) signInPath(id string) string {
	return filepath.Join(m.dataDir, signInsFolder, id+".json")
}

// seal encrypts a sign-in for its file; the id is bound to it, so files cannot be swapped.
func seal(key []byte, id string, plain []byte) (string, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return sealPrefix + base64.StdEncoding.EncodeToString(gcm.Seal(nonce, nonce, plain, []byte(id))), nil
}

// unseal decrypts a sign-in's file.
func unseal(key []byte, id, sealed string) ([]byte, error) {
	data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(strings.TrimSpace(sealed), sealPrefix))
	if err != nil || !strings.HasPrefix(sealed, sealPrefix) {
		return nil, errors.New("not a sign-in file")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(data) < gcm.NonceSize() {
		return nil, errors.New("not a sign-in file")
	}
	return gcm.Open(nil, data[:gcm.NonceSize()], data[gcm.NonceSize():], []byte(id))
}

// loadSignIn reads a sign-in; nil when there is none or it cannot be read with this key.
func (m *Module) loadSignIn(resource, account string) (*SignIn, error) {
	id := signInID(resource, account)
	data, err := os.ReadFile(m.signInPath(id))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	key, err := m.secretsKey()
	if err != nil {
		return nil, err
	}
	plain, err := unseal(key, id, string(data))
	if err != nil {
		m.logger().Warn("a sign-in could not be read with this NEXALWARE_SECRETS_KEY; signing in again", "file", id)
		return nil, nil
	}
	var s SignIn
	if err := json.Unmarshal(plain, &s); err != nil {
		return nil, nil
	}
	return &s, nil
}

// saveSignIn writes a sign-in, encrypted, readable only by the engine's user.
func (m *Module) saveSignIn(s *SignIn) error {
	key, err := m.secretsKey()
	if err != nil {
		return err
	}
	plain, err := json.Marshal(s)
	if err != nil {
		return err
	}
	id := signInID(s.Found.Resource, s.Account)
	sealed, err := seal(key, id, plain)
	if err != nil {
		return err
	}
	return writeSealed(filepath.Join(m.dataDir, signInsFolder), id, sealed)
}

// ListSignIns returns every sign-in this engine keeps, by server and account; tokens are left out.
func (m *Module) ListSignIns() ([]SignIn, error) {
	key, err := m.secretsKey()
	if err != nil {
		return nil, err
	}
	files, err := filepath.Glob(filepath.Join(m.dataDir, signInsFolder, "*.json"))
	if err != nil {
		return nil, err
	}
	var out []SignIn
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		plain, err := unseal(key, strings.TrimSuffix(filepath.Base(f), ".json"), string(data))
		if err != nil {
			continue
		}
		var s SignIn
		if json.Unmarshal(plain, &s) == nil {
			s.Token = oauth.Token{Expires: s.Token.Expires, Scope: s.Token.Scope}
			s.App = oauth.App{}
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Server+"\x00"+out[i].Account < out[j].Server+"\x00"+out[j].Account
	})
	return out, nil
}

// SignOut removes the sign-ins to a server, given by name or address, for one account (or every
// account with all), closes their connections, and returns how many it removed.
func (m *Module) SignOut(server, account string, all bool) (int, error) {
	list, err := m.ListSignIns()
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, s := range list {
		if s.Server != server && s.Found.Resource != server {
			continue
		}
		if !all && s.Account != account {
			continue
		}
		if err := os.Remove(m.signInPath(signInID(s.Found.Resource, s.Account))); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return removed, err
		}
		m.pool.closeSignedIn(s.Found.Resource, s.Account)
		removed++
	}
	return removed, nil
}

// tokenFor returns how a connection gets the account's access token: renewed shortly before it
// expires, and empty when nobody signed in yet, so the server asks for a sign-in.
func (m *Module) tokenFor(resource, account string) func(ctx context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		s, err := m.loadSignIn(resource, account)
		if err != nil || s == nil {
			return "", err
		}
		if s.Token.Expires.IsZero() || time.Until(s.Token.Expires) > renewBefore {
			return s.Token.Access, nil
		}
		lock := m.renewLock(signInID(resource, account))
		lock.Lock()
		defer lock.Unlock()
		if again, err := m.loadSignIn(resource, account); err == nil && again != nil && time.Until(again.Token.Expires) > renewBefore {
			return again.Token.Access, nil
		}
		if s.Token.Refresh == "" {
			return s.Token.Access, nil
		}
		renewed, err := oauth.Renew(ctx, signInHTTP(), s.Found, s.App, s.Token.Refresh)
		var refused *oauth.Error
		if errors.As(err, &refused) {
			m.logger().Info("a sign-in could not be renewed; the person signs in again", "mcp", s.Server, "reason", refused.Code)
			_ = os.Remove(m.signInPath(signInID(resource, account)))
			return "", nil
		}
		if err != nil {
			return "", fmt.Errorf("renewing the sign-in to %s failed: %w", s.Server, err)
		}
		if renewed.Scope == "" {
			renewed.Scope = s.Token.Scope
		}
		s.Token = renewed
		if err := m.saveSignIn(s); err != nil {
			return "", err
		}
		return s.Token.Access, nil
	}
}

// renewLock returns the lock held while one sign-in is renewed.
func (m *Module) renewLock(id string) *sync.Mutex {
	m.signIns.mu.Lock()
	defer m.signIns.mu.Unlock()
	if m.signIns.renewing == nil {
		m.signIns.renewing = map[string]*sync.Mutex{}
	}
	l, ok := m.signIns.renewing[id]
	if !ok {
		l = &sync.Mutex{}
		m.signIns.renewing[id] = l
	}
	return l
}

// returnAddress is where the browser comes back after signing in.
func (m *Module) returnAddress() string {
	if a := m.Policy().ReturnAddress; a != "" {
		return a
	}
	return defaultReturnAddress
}

// SetupProblem is a problem the developer must fix, with plain words for the person using the app.
//
// Fields:
//
//	ForPerson: What the person is told.
//	Details: What the developer is told.
type SetupProblem struct {
	ForPerson string
	Details   string
}

// Error returns the details for the developer.
func (e *SetupProblem) Error() string {
	return e.Details
}

// SignInFor signs an account in to a server that asked for it: it builds the link, has ask show it
// to the person, and waits until they signed in, up to 10 minutes or until ctx ends.
func (m *Module) SignInFor(ctx context.Context, need *SignInNeeded, ask func(SignInAsk) error) error {
	key, err := m.secretsKey()
	if err != nil || key == nil {
		return err
	}
	p, link, err := m.beginSignIn(ctx, need)
	if err != nil {
		return &SetupProblem{Details: err.Error(), ForPerson: fmt.Sprintf("I can't sign you in to %s right now, so I had to "+
			"stop. Please try again later; if it keeps happening, let the app's team know.", need.Server.Name)}
	}
	defer m.dropPending(p)
	site := ""
	if u, err := url.Parse(link); err == nil {
		site = u.Host
	}
	if err := ask(SignInAsk{Server: need.Server.Name, Link: link, Site: site, User: need.Account}); err != nil {
		return err
	}
	select {
	case err := <-p.done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Until(p.expires)):
		if p.reused {
			m.forgetApp(p.appFile)
		}
		return fmt.Errorf("nobody signed in to the %q server within %d minutes, so it stopped waiting; try again for a new link",
			need.Server.Name, int(signInWait.Minutes()))
	}
}

// beginSignIn finds the server's sign-in service, registers when needed, and makes the link.
func (m *Module) beginSignIn(ctx context.Context, need *SignInNeeded) (*pending, string, error) {
	hc := signInHTTP()
	found, err := oauth.Discover(ctx, hc, need.Server.URL, need.Challenge)
	if err != nil {
		return nil, "", fmt.Errorf("the %q server needs a sign-in, but its sign-in service could not be used: %w", need.Server.Name, err)
	}
	if len(need.Server.SignInPermissions) > 0 {
		found.Scope = strings.Join(need.Server.SignInPermissions, " ")
	}
	ownApp := need.Server.SignInAppID != ""
	if !ownApp && found.Service.RegistrationEndpoint == "" {
		return nil, "", noRegistration(need.Server.Name, found.Service.Issuer, m.returnAddress())
	}
	redirect, err := m.returnPage(ownApp)
	if err != nil {
		return nil, "", err
	}
	var app oauth.App
	var appFile string
	var reused bool
	if ownApp {
		k := keys{getenv: m.getenv()}
		if app.ID, err = k.lookup(need.Server.Name, need.Server.SignInAppID); err != nil {
			return nil, "", err
		}
		if app.Secret, err = k.lookup(need.Server.Name, need.Server.SignInAppSecret); err != nil {
			return nil, "", err
		}
	} else if app, appFile, reused, err = m.appFor(ctx, hc, found.Service, redirect); err != nil {
		return nil, "", fmt.Errorf("the %q server: %w", need.Server.Name, err)
	}
	verifier, challenge := oauth.PKCE()
	state := oauth.Random(32)
	p := &pending{server: need.Server, account: need.Account, found: found, app: app, verifier: verifier, redirect: redirect,
		expires: time.Now().Add(signInWait), done: make(chan error, 1), appFile: appFile, reused: reused}
	m.signIns.mu.Lock()
	if m.signIns.pending == nil {
		m.signIns.pending = map[string]*pending{}
	}
	for st, old := range m.signIns.pending {
		if time.Now().After(old.expires) {
			delete(m.signIns.pending, st)
		}
	}
	if len(m.signIns.pending) >= maxPending {
		m.signIns.mu.Unlock()
		return nil, "", errors.New("too many sign-ins are waiting for people; try again in a few minutes")
	}
	m.signIns.pending[state] = p
	m.signIns.mu.Unlock()
	return p, oauth.Link(found, app, redirect, state, challenge), nil
}

// noRegistration explains how to sign in to a service that does not let apps register themselves.
func noRegistration(server, issuer, redirect string) error {
	return fmt.Errorf("the %q server's sign-in service (%s) does not let apps register themselves.\n\n"+
		"  1. Register an app with that service once, with this return address: %s\n"+
		"  2. Put its id and secret in .env, e.g. %s_APP_ID=... and %s_APP_SECRET=...\n"+
		"  3. Name them in the server's settings: sign_in_app_id=%q, sign_in_app_secret=%q\n"+
		"     (on the command line: --app-id %[6]s --app-secret %[7]s)\n"+
		"  4. Run your program again",
		server, issuer, redirect, envStem(server), envStem(server), envStem(server)+"_APP_ID", envStem(server)+"_APP_SECRET")
}

// CanSignIn reports what would stop anyone signing in to a server that asked for it, before anyone
// tries: a sign-in service that cannot be found, one that does not let apps register themselves
// when the developer named no app of their own, or app keys missing from .env.
func (m *Module) CanSignIn(ctx context.Context, need *SignInNeeded) error {
	found, err := oauth.Discover(ctx, signInHTTP(), need.Server.URL, need.Challenge)
	if err != nil {
		return fmt.Errorf("the %q server needs a sign-in, but its sign-in service could not be used: %w", need.Server.Name, err)
	}
	if need.Server.SignInAppID == "" {
		if found.Service.RegistrationEndpoint == "" {
			return noRegistration(need.Server.Name, found.Service.Issuer, m.returnAddress())
		}
		return nil
	}
	k := keys{getenv: m.getenv()}
	if _, err := k.lookup(need.Server.Name, need.Server.SignInAppID); err != nil {
		return err
	}
	_, err = k.lookup(need.Server.Name, need.Server.SignInAppSecret)
	return err
}

// envStem is a server's name as the start of a variable name in .env.
func envStem(server string) string {
	return strings.ToUpper(notNameChars.ReplaceAllString(server, "_"))
}

// dropPending forgets a sign-in that ended.
func (m *Module) dropPending(p *pending) {
	m.signIns.mu.Lock()
	defer m.signIns.mu.Unlock()
	for st, q := range m.signIns.pending {
		if q == p {
			delete(m.signIns.pending, st)
		}
	}
}

// FinishSignIn completes a sign-in with what the sign-in service sent back to the return address,
// and returns the server's name and the account.
func (m *Module) FinishSignIn(ctx context.Context, state, code, refused, issuer string) (string, string, error) {
	m.signIns.mu.Lock()
	p, ok := m.signIns.pending[state]
	if ok {
		delete(m.signIns.pending, state)
	}
	m.signIns.mu.Unlock()
	if !ok || state == "" || time.Now().After(p.expires) {
		return "", "", errors.New("this sign-in link is old or was already used; start again for a new one")
	}
	if refused != "" {
		if refused == "invalid_client" || refused == "unauthorized_client" {
			m.forgetApp(p.appFile)
		}
		err := fmt.Errorf("signing in to the %q server was cancelled (%s)", p.server.Name, refused)
		p.end(err)
		return p.server.Name, p.account, err
	}
	if want := p.found.Service.Issuer; want != "" && (issuer != want && (issuer != "" || p.found.Service.SendsIssuer)) {
		err := fmt.Errorf("signing in to the %q server was refused: the answer did not come from its sign-in service %s", p.server.Name, want)
		p.end(err)
		return p.server.Name, p.account, err
	}
	token, err := oauth.Exchange(ctx, signInHTTP(), p.found, p.app, code, p.verifier, p.redirect)
	if err != nil {
		if oauth.AppForgotten(err) {
			m.forgetApp(p.appFile)
		}
		err = fmt.Errorf("signing in to the %q server failed: %w", p.server.Name, err)
		p.end(err)
		return p.server.Name, p.account, err
	}
	s := &SignIn{Server: p.server.Name, Account: p.account, Found: p.found, App: p.app, Token: token, Redirect: p.redirect, SignedIn: time.Now()}
	if err := m.saveSignIn(s); err != nil {
		p.end(err)
		return p.server.Name, p.account, err
	}
	m.logger().Info("signed in to an MCP server", "mcp", p.server.Name, "user", p.account)
	p.end(nil)
	return p.server.Name, p.account, nil
}

// returnPage starts the page the browser comes back to and returns its address. A return address
// in nexalware.toml is used as it is. Otherwise the page is on this computer, at port 47619 when it
// is free, or the next free one of the 9 after it, so several engines on one computer can each take
// sign-ins. fixed keeps to port 47619, for apps the developer registered with that exact address.
func (m *Module) returnPage(fixed bool) (string, error) {
	if a := m.Policy().ReturnAddress; a != "" {
		return a, m.servePage(a)
	}
	m.signIns.mu.Lock()
	open := m.signIns.pageAddr
	if m.signIns.page == nil {
		open = ""
	}
	m.signIns.mu.Unlock()
	if open != "" && (!fixed || "http://"+open+returnPath == defaultReturnAddress) {
		return "http://" + open + returnPath, nil
	}
	tries := returnPortTries
	if fixed {
		tries = 1
	}
	var err error
	for port := firstReturnPort; port < firstReturnPort+tries; port++ {
		address := fmt.Sprintf("http://127.0.0.1:%d%s", port, returnPath)
		if err = m.servePage(address); err == nil {
			return address, nil
		}
	}
	return "", err
}

// servePage starts the page the browser comes back to, when the return address is on this computer
// and the page is not running yet. Apps on a server use their own address and FinishSignIn instead.
func (m *Module) servePage(address string) error {
	u, err := url.Parse(address)
	if err != nil {
		return fmt.Errorf("the sign-in return address %q is not a web address", address)
	}
	if u.Scheme != "http" || !oauth.Loopback(u.Hostname()) {
		return nil
	}
	m.signIns.mu.Lock()
	defer m.signIns.mu.Unlock()
	if m.signIns.page != nil && m.signIns.pageAddr == u.Host {
		return nil
	}
	ln, err := net.Listen("tcp", u.Host)
	if err != nil {
		return fmt.Errorf("the engine cannot open the sign-in return page at %s: another program uses that port.\n\n"+
			"  1. Open nexalware.toml\n"+
			"  2. Under [tools.mcp], set sign_in_return_address = \"http://127.0.0.1:<another port>%s\"\n"+
			"  3. Restart the engine and try again", u.Host, u.Path)
	}
	path := u.Path
	if path == "" {
		path = "/"
	}
	mux := http.NewServeMux()
	mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		q := r.URL.Query()
		ctx, cancel := context.WithTimeout(r.Context(), signInCallTime)
		defer cancel()
		server, _, err := m.FinishSignIn(ctx, q.Get("state"), q.Get("code"), q.Get("error"), q.Get("iss"))
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, signedInPage("Not signed in", err.Error()))
			return
		}
		fmt.Fprint(w, signedInPage("Signed in", "You are signed in to "+server+". You can close this tab and go back."))
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	if m.signIns.page != nil {
		m.signIns.oldPages = append(m.signIns.oldPages, m.signIns.page)
	}
	m.signIns.page, m.signIns.pageAddr = srv, u.Host
	return nil
}

// signedInPage is the small page the browser shows after signing in.
func signedInPage(title, message string) string {
	return "<!DOCTYPE html><html><head><meta charset=\"utf-8\"><title>" + html.EscapeString(title) +
		"</title></head><body style=\"font-family:system-ui,sans-serif;max-width:36rem;margin:4rem auto;padding:0 1rem\"><h1>" +
		html.EscapeString(title) + "</h1><p>" + html.EscapeString(message) + "</p><p style=\"color:#667\">Nexalware AgentOS</p></body></html>"
}

// stopPage stops the sign-in return page.
func (m *Module) stopPage() {
	m.signIns.mu.Lock()
	pages := append(m.signIns.oldPages, m.signIns.page)
	m.signIns.page, m.signIns.oldPages = nil, nil
	for _, p := range m.signIns.pending {
		p.end(errors.New("the engine stopped"))
	}
	m.signIns.pending = nil
	m.signIns.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for _, page := range pages {
		if page != nil {
			_ = page.Shutdown(ctx)
		}
	}
}

// signInNeeded turns a server's 401 into what is needed to sign in; with a key in its headers the
// key was refused, which signing in cannot fix.
func signInNeeded(server MCPServer, account string, keyGiven bool, err error) error {
	var ns *mcp.NeedsSignIn
	if !errors.As(err, &ns) {
		return err
	}
	if keyGiven {
		return fmt.Errorf("the %q server refused the key in its headers; check that it is right and has not expired", server.Name)
	}
	if server.EachUserHasOwnAccount && account == "" {
		return accountProblem(server.Name, fmt.Sprintf("each person signs in to %s with their own account, so it must know who this is.\n\n"+
			"  - Say who, e.g. labels=Labels(user=\"me\") when you run the agent, or %s.for_user(\"me\") outside an agent\n"+
			"  - If everyone should share one account: set each_user_has_own_account=False", server.Name, server.Name))
	}
	return &SignInNeeded{Server: server, Account: account, Challenge: ns.Challenge}
}

// OpenLink opens a web address in the person's browser; it opens only http and https addresses.
func OpenLink(link string) error {
	u, err := url.Parse(link)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return fmt.Errorf("%q is not a web address", link)
	}
	opener := map[string][]string{"darwin": {"open"}, "windows": {"rundll32.exe", "url.dll,FileProtocolHandler"}}[runtime.GOOS]
	if opener == nil {
		opener = []string{"xdg-open"}
	}
	cmd := exec.Command(opener[0], append(opener[1:], u.String())...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
