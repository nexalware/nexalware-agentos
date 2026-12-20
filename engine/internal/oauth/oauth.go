// Package oauth signs in to MCP servers on the internet the way the MCP authorization standard says:
// it finds the server's sign-in service (RFC 9728, RFC 8414), registers the engine with it when the
// service allows (RFC 7591), builds a sign-in link with PKCE (RFC 7636) for one server (RFC 8707),
// and swaps the answer for tokens, which it renews.
package oauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	maxBody       = 1 << 20
	clientName    = "Nexalware AgentOS"
	pkceMethod    = "S256"
	grantCode     = "authorization_code"
	grantRefresh  = "refresh_token"
	formType      = "application/x-www-form-urlencoded"
	jsonType      = "application/json"
	authBasic     = "client_secret_basic"
	authPost      = "client_secret_post"
	wellKnownRes  = "/.well-known/oauth-protected-resource"
	wellKnownAuth = "/.well-known/oauth-authorization-server"
	wellKnownOIDC = "/.well-known/openid-configuration"
)

// Metadata is what a sign-in service says about itself.
//
// Fields:
//
//	Issuer: The service's address.
//	AuthorizationEndpoint: Where the person signs in.
//	TokenEndpoint: Where the engine gets and renews tokens.
//	RegistrationEndpoint: Where apps register themselves; empty when they cannot.
//	CodeChallengeMethods: The PKCE methods it accepts; empty when it does not say.
//	TokenAuthMethods: How apps with a secret prove it; empty means client_secret_basic.
//	SendsIssuer: The service names itself (iss) when it sends the browser back (RFC 9207).
type Metadata struct {
	Issuer                string   `json:"issuer"`
	AuthorizationEndpoint string   `json:"authorization_endpoint"`
	TokenEndpoint         string   `json:"token_endpoint"`
	RegistrationEndpoint  string   `json:"registration_endpoint,omitempty"`
	CodeChallengeMethods  []string `json:"code_challenge_methods_supported,omitempty"`
	TokenAuthMethods      []string `json:"token_endpoint_auth_methods_supported,omitempty"`
	SendsIssuer           bool     `json:"authorization_response_iss_parameter_supported,omitempty"`
}

// Found is what discovery found for one server.
//
// Fields:
//
//	Resource: The server's address, which sign-ins are kept under.
//	Audience: The resource the sign-in service makes tokens for, as the server's metadata names it
//	  when it covers the server's address, e.g. https://mcp.slack.com for https://mcp.slack.com/mcp;
//	  empty means Resource.
//	Service: Its sign-in service.
//	Scope: The permissions to ask for; empty lets the service choose.
type Found struct {
	Resource string   `json:"resource"`
	Audience string   `json:"audience,omitempty"`
	Service  Metadata `json:"service"`
	Scope    string   `json:"scope,omitempty"`
}

// audience is the resource sent to the sign-in service.
func (f Found) audience() string {
	if f.Audience != "" {
		return f.Audience
	}
	return f.Resource
}

// covers reports whether a resource the server's metadata names is the server's address or a part
// of the same site above it, so a server cannot ask for tokens meant for another site.
func covers(named, resource string) bool {
	n, err1 := url.Parse(named)
	r, err2 := url.Parse(resource)
	if err1 != nil || err2 != nil || n.Scheme != r.Scheme || n.Host != r.Host || n.RawQuery != "" {
		return false
	}
	base := strings.TrimSuffix(n.Path, "/")
	return r.Path == n.Path || base == "" || r.Path == base || strings.HasPrefix(r.Path, base+"/")
}

// App is the engine as registered with a sign-in service.
//
// Fields:
//
//	ID: Its client id.
//	Secret: Its client secret; empty for apps that have none.
//	SecretExpires: When the service stops accepting Secret; zero when it does not say.
type App struct {
	ID            string    `json:"id"`
	Secret        string    `json:"secret,omitempty"`
	SecretExpires time.Time `json:"secret_expires,omitzero"`
}

// Token is a sign-in's tokens.
//
// Fields:
//
//	Access: Sent to the server with every request.
//	Refresh: Gets a new access token; empty when the service gives none.
//	Expires: When Access stops working; zero when the service does not say.
//	Scope: The permissions given.
type Token struct {
	Access  string    `json:"access"`
	Refresh string    `json:"refresh,omitempty"`
	Expires time.Time `json:"expires,omitzero"`
	Scope   string    `json:"scope,omitempty"`
}

// Error is an answer from a sign-in service that says no.
//
// Fields:
//
//	Code: Its error code, e.g. invalid_grant.
//	Description: Its explanation, when it gave one.
type Error struct {
	Code        string
	Description string
}

// Error says what the service answered.
func (e *Error) Error() string {
	if e.Description != "" {
		return fmt.Sprintf("the sign-in service said %s: %s", e.Code, e.Description)
	}
	return "the sign-in service said " + e.Code
}

// CheckURL checks that a sign-in address is https, or http on this computer.
func CheckURL(address string) (*url.URL, error) {
	u, err := url.Parse(address)
	if err != nil || u.Host == "" || u.Fragment != "" {
		return nil, fmt.Errorf("%q is not a usable web address", address)
	}
	if u.Scheme == "https" || (u.Scheme == "http" && Loopback(u.Hostname())) {
		return u, nil
	}
	return nil, fmt.Errorf("%s does not use https, so a sign-in through it could be read on the way", address)
}

// Loopback reports whether a host is this computer.
func Loopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Resource is a server's address as tokens are made for it: lower-case scheme and host, no fragment.
func Resource(server string) (string, error) {
	u, err := url.Parse(server)
	if err != nil {
		return "", fmt.Errorf("%q is not a usable web address", server)
	}
	u.Scheme, u.Host, u.Fragment, u.RawFragment = strings.ToLower(u.Scheme), strings.ToLower(u.Host), "", ""
	if _, err := CheckURL(u.String()); err != nil {
		return "", err
	}
	return u.String(), nil
}

// Challenge reads a WWW-Authenticate header's Bearer parameters, such as resource_metadata and scope.
func Challenge(header string) map[string]string {
	out := map[string]string{}
	rest := strings.TrimSpace(header)
	if len(rest) < 6 || !strings.EqualFold(rest[:6], "bearer") {
		return out
	}
	rest = rest[6:]
	for {
		rest = strings.TrimLeft(rest, " ,")
		key, after, ok := strings.Cut(rest, "=")
		if !ok {
			return out
		}
		key = strings.ToLower(strings.TrimSpace(key))
		var value string
		if strings.HasPrefix(after, `"`) {
			end := 1
			for end < len(after) && (after[end] != '"' || after[end-1] == '\\') {
				end++
			}
			value = strings.ReplaceAll(after[1:min(end, len(after))], `\"`, `"`)
			rest = after[min(end+1, len(after)):]
		} else {
			value, rest, _ = strings.Cut(after, ",")
			value = strings.TrimSpace(value)
		}
		out[key] = value
	}
}

// Discover finds the sign-in service of a server that answered 401 with challenge.
func Discover(ctx context.Context, hc *http.Client, server, challenge string) (Found, error) {
	resource, err := Resource(server)
	if err != nil {
		return Found{}, err
	}
	params := Challenge(challenge)
	found := Found{Resource: resource, Scope: params["scope"]}
	var prm struct {
		Resource             string   `json:"resource"`
		AuthorizationServers []string `json:"authorization_servers"`
		ScopesSupported      []string `json:"scopes_supported"`
	}
	candidates := protectedResourceURLs(resource)
	if given := params["resource_metadata"]; given != "" {
		candidates = []string{given}
	}
	var issuer string
	for _, c := range candidates {
		if getJSON(ctx, hc, c, &prm) == nil && len(prm.AuthorizationServers) > 0 {
			issuer = prm.AuthorizationServers[0]
			break
		}
	}
	if issuer == "" {
		u, _ := url.Parse(resource)
		issuer = u.Scheme + "://" + u.Host
	}
	if prm.Resource != "" && prm.Resource != resource && covers(prm.Resource, resource) {
		found.Audience = prm.Resource
	}
	if found.Scope == "" && len(prm.ScopesSupported) > 0 {
		found.Scope = strings.Join(prm.ScopesSupported, " ")
	}
	found.Service, err = serviceMetadata(ctx, hc, issuer)
	if err != nil {
		return Found{}, err
	}
	if len(found.Service.CodeChallengeMethods) > 0 && !slices.Contains(found.Service.CodeChallengeMethods, pkceMethod) {
		return Found{}, fmt.Errorf("the sign-in service %s does not support PKCE (S256), which keeps sign-ins safe, so it is not used", issuer)
	}
	for _, endpoint := range []string{found.Service.AuthorizationEndpoint, found.Service.TokenEndpoint} {
		if _, err := CheckURL(endpoint); err != nil {
			return Found{}, fmt.Errorf("the sign-in service %s: %w", issuer, err)
		}
	}
	if found.Service.RegistrationEndpoint != "" {
		if _, err := CheckURL(found.Service.RegistrationEndpoint); err != nil {
			found.Service.RegistrationEndpoint = ""
		}
	}
	return found, nil
}

// protectedResourceURLs are where a server's metadata may be: with its path, then at its root.
func protectedResourceURLs(resource string) []string {
	u, _ := url.Parse(resource)
	root := u.Scheme + "://" + u.Host + wellKnownRes
	if path := strings.TrimRight(u.Path, "/"); path != "" {
		return []string{root + path, root}
	}
	return []string{root}
}

// serviceMetadata reads a sign-in service's metadata, trying the places RFC 8414 and OpenID name,
// and falls back to the default addresses older servers use.
func serviceMetadata(ctx context.Context, hc *http.Client, issuer string) (Metadata, error) {
	u, err := CheckURL(issuer)
	if err != nil {
		return Metadata{}, err
	}
	origin := u.Scheme + "://" + u.Host
	path := strings.TrimRight(u.Path, "/")
	tries := []string{origin + wellKnownAuth + path, origin + wellKnownOIDC + path}
	if path != "" {
		tries = append(tries, origin+path+wellKnownOIDC)
	}
	for _, t := range tries {
		var md Metadata
		if getJSON(ctx, hc, t, &md) == nil && md.AuthorizationEndpoint != "" && md.TokenEndpoint != "" {
			return md, nil
		}
	}
	if path != "" {
		return Metadata{}, fmt.Errorf("the sign-in service %s does not describe itself, so the engine cannot sign in to it", issuer)
	}
	return Metadata{Issuer: origin, AuthorizationEndpoint: origin + "/authorize", TokenEndpoint: origin + "/token",
		RegistrationEndpoint: origin + "/register"}, nil
}

// getJSON reads a JSON document.
func getJSON(ctx context.Context, hc *http.Client, address string, into any) error {
	if _, err := CheckURL(address); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", jsonType)
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %s", address, resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(into)
}

// Register registers the engine with a sign-in service that lets apps register themselves.
func Register(ctx context.Context, hc *http.Client, md Metadata, redirect string) (App, error) {
	if md.RegistrationEndpoint == "" {
		return App{}, errors.New("the sign-in service does not let apps register themselves")
	}
	body, _ := json.Marshal(map[string]any{
		"client_name": clientName, "redirect_uris": []string{redirect}, "grant_types": []string{grantCode, grantRefresh},
		"response_types": []string{"code"}, "token_endpoint_auth_method": "none",
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, md.RegistrationEndpoint, strings.NewReader(string(body)))
	if err != nil {
		return App{}, err
	}
	req.Header.Set("Content-Type", jsonType)
	req.Header.Set("Accept", jsonType)
	var out struct {
		ClientID       string `json:"client_id"`
		ClientSecret   string `json:"client_secret"`
		SecretExpireAt int64  `json:"client_secret_expires_at"`
	}
	if err := do(hc, req, &out); err != nil {
		return App{}, fmt.Errorf("registering with the sign-in service failed: %w", err)
	}
	if out.ClientID == "" {
		return App{}, errors.New("the sign-in service registered the engine but gave no client id")
	}
	app := App{ID: out.ClientID, Secret: out.ClientSecret}
	if out.ClientSecret != "" && out.SecretExpireAt > 0 {
		app.SecretExpires = time.Unix(out.SecretExpireAt, 0)
	}
	return app, nil
}

// PKCE makes a new verifier and its S256 challenge.
func PKCE() (verifier, challenge string) {
	verifier = Random(32)
	sum := sha256.Sum256([]byte(verifier))
	return verifier, base64.RawURLEncoding.EncodeToString(sum[:])
}

// Random returns n random bytes as URL-safe text.
func Random(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// Link is the address where the person signs in.
func Link(f Found, app App, redirect, state, challenge string) string {
	u, _ := url.Parse(f.Service.AuthorizationEndpoint)
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", app.ID)
	q.Set("redirect_uri", redirect)
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", pkceMethod)
	q.Set("resource", f.audience())
	if f.Scope != "" {
		q.Set("scope", f.Scope)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// Exchange swaps the code the person's sign-in returned for tokens.
func Exchange(ctx context.Context, hc *http.Client, f Found, app App, code, verifier, redirect string) (Token, error) {
	form := url.Values{"grant_type": {grantCode}, "code": {code}, "code_verifier": {verifier},
		"redirect_uri": {redirect}, "resource": {f.audience()}}
	return token(ctx, hc, f.Service, app, form)
}

// Renew gets a new access token with a refresh token; the old refresh token is kept when the service
// does not give a new one.
func Renew(ctx context.Context, hc *http.Client, f Found, app App, refresh string) (Token, error) {
	form := url.Values{"grant_type": {grantRefresh}, "refresh_token": {refresh}, "resource": {f.audience()}}
	t, err := token(ctx, hc, f.Service, app, form)
	if err == nil && t.Refresh == "" {
		t.Refresh = refresh
	}
	return t, err
}

// AppForgotten reports whether a service's answer means it no longer knows the app, so the engine
// should register again.
func AppForgotten(err error) bool {
	var e *Error
	return errors.As(err, &e) && (e.Code == "invalid_client" || e.Code == "unauthorized_client")
}

// token asks the token endpoint for tokens.
func token(ctx context.Context, hc *http.Client, md Metadata, app App, form url.Values) (Token, error) {
	useBasic := app.Secret != "" && (len(md.TokenAuthMethods) == 0 || slices.Contains(md.TokenAuthMethods, authBasic))
	if !useBasic {
		form.Set("client_id", app.ID)
		if app.Secret != "" {
			form.Set("client_secret", app.Secret)
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, md.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return Token{}, err
	}
	req.Header.Set("Content-Type", formType)
	req.Header.Set("Accept", jsonType)
	if useBasic {
		req.SetBasicAuth(url.QueryEscape(app.ID), url.QueryEscape(app.Secret))
	}
	var out struct {
		AccessToken  string          `json:"access_token"`
		TokenType    string          `json:"token_type"`
		ExpiresIn    json.RawMessage `json:"expires_in"`
		RefreshToken string          `json:"refresh_token"`
		Scope        string          `json:"scope"`
		Error        string          `json:"error"`
		Description  string          `json:"error_description"`
	}
	if err := do(hc, req, &out); err != nil {
		return Token{}, err
	}
	if out.Error != "" {
		return Token{}, &Error{Code: out.Error, Description: out.Description}
	}
	if out.AccessToken == "" {
		return Token{}, errors.New("the sign-in service gave no access token")
	}
	if strings.EqualFold(out.TokenType, "dpop") || strings.EqualFold(out.TokenType, "mac") {
		return Token{}, fmt.Errorf("the sign-in service gave a %s token, which MCP servers do not take", out.TokenType)
	}
	t := Token{Access: out.AccessToken, Refresh: out.RefreshToken, Scope: out.Scope}
	if seconds, err := strconv.ParseFloat(strings.Trim(string(out.ExpiresIn), `"`), 64); err == nil && seconds > 0 {
		t.Expires = time.Now().Add(time.Duration(seconds * float64(time.Second)))
	}
	return t, nil
}

// do sends a request and reads its JSON answer, or the service's error.
func do(hc *http.Client, req *http.Request, into any) error {
	if _, err := CheckURL(req.URL.String()); err != nil {
		return err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		var e struct {
			Code        string `json:"error"`
			Description string `json:"error_description"`
		}
		if json.Unmarshal(body, &e) == nil && e.Code != "" {
			return &Error{Code: e.Code, Description: e.Description}
		}
		return fmt.Errorf("the sign-in service answered %s", resp.Status)
	}
	if err := json.Unmarshal(body, into); err != nil {
		if values, perr := url.ParseQuery(string(body)); perr == nil && values.Get("error") != "" {
			return &Error{Code: values.Get("error"), Description: values.Get("error_description")}
		}
		return fmt.Errorf("the sign-in service's answer could not be read: %w", err)
	}
	return nil
}
