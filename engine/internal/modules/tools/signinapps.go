package tools

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/nexalware/nexalware-agentos/engine/internal/oauth"
)

const (
	appsFolder  = "sign-in-apps"
	appIDPrefix = "app-"
)

// registeredApp is the engine as registered with one sign-in service, kept so that every later
// sign-in to that service, for any user, uses the same app instead of registering again.
//
// Fields:
//
//	App: The client id and secret the service gave.
//	Endpoint: The service's registration endpoint.
//	Redirect: The return address it was registered with.
//	Registered: When it was registered.
type registeredApp struct {
	App        oauth.App `json:"app"`
	Endpoint   string    `json:"endpoint"`
	Redirect   string    `json:"redirect"`
	Registered time.Time `json:"registered"`
}

// appFileID names a registered app's file by the service and the return address.
func appFileID(endpoint, redirect string) string {
	sum := sha256.Sum256([]byte(endpoint + "\x00" + redirect))
	return appIDPrefix + hex.EncodeToString(sum[:16])
}

// usable reports whether a kept app can still start a sign-in: it has an id, and its secret, if it
// has one with an end, lasts past the longest sign-in.
func (a registeredApp) usable() bool {
	if a.App.ID == "" {
		return false
	}
	return a.App.SecretExpires.IsZero() || time.Until(a.App.SecretExpires) > signInWait+renewBefore
}

// appFor returns the engine's app at a sign-in service that lets apps register themselves: the one
// kept from before, or a new registration, which is then kept. It also returns the app's file id, so
// a sign-in that shows the service forgot the app can drop it, and whether the app was kept from
// before. Registrations wait for each other, so people signing in at the same moment share one app.
func (m *Module) appFor(ctx context.Context, hc *http.Client, md oauth.Metadata, redirect string) (oauth.App, string, bool, error) {
	key, err := m.secretsKey()
	if err != nil {
		return oauth.App{}, "", false, err
	}
	id := appFileID(md.RegistrationEndpoint, redirect)
	m.signIns.registering.Lock()
	defer m.signIns.registering.Unlock()
	if kept, ok := m.loadApp(key, id); ok && kept.usable() && kept.Endpoint == md.RegistrationEndpoint && kept.Redirect == redirect {
		return kept.App, id, true, nil
	}
	app, err := oauth.Register(ctx, hc, md, redirect)
	if err != nil {
		return oauth.App{}, "", false, err
	}
	kept := registeredApp{App: app, Endpoint: md.RegistrationEndpoint, Redirect: redirect, Registered: time.Now()}
	if err := m.saveApp(key, id, kept); err != nil {
		m.logger().Warn("the app registered with a sign-in service could not be kept; the next sign-in registers again",
			"endpoint", md.RegistrationEndpoint, "error", err)
	}
	return app, id, false, nil
}

// loadApp reads a kept app; false when there is none or it cannot be read with this key.
func (m *Module) loadApp(key []byte, id string) (registeredApp, bool) {
	data, err := os.ReadFile(filepath.Join(m.dataDir, appsFolder, id+".json"))
	if err != nil {
		return registeredApp{}, false
	}
	plain, err := unseal(key, id, string(data))
	if err != nil {
		return registeredApp{}, false
	}
	var a registeredApp
	if json.Unmarshal(plain, &a) != nil {
		return registeredApp{}, false
	}
	return a, true
}

// saveApp keeps an app encrypted, bound to its file's id.
func (m *Module) saveApp(key []byte, id string, a registeredApp) error {
	plain, err := json.Marshal(a)
	if err != nil {
		return err
	}
	sealed, err := seal(key, id, plain)
	if err != nil {
		return err
	}
	return writeSealed(filepath.Join(m.dataDir, appsFolder), id, sealed)
}

// forgetApp drops a kept app, so the next sign-in registers again; used when a sign-in through it
// shows that the service no longer knows it. Sign-ins already made with it keep working until the
// service refuses them.
func (m *Module) forgetApp(id string) {
	if id == "" {
		return
	}
	m.signIns.registering.Lock()
	defer m.signIns.registering.Unlock()
	if err := os.Remove(filepath.Join(m.dataDir, appsFolder, id+".json")); err != nil && !errors.Is(err, fs.ErrNotExist) {
		m.logger().Warn("a sign-in app the service forgot could not be removed", "file", id, "error", err)
		return
	}
	m.logger().Info("forgot an app the sign-in service no longer knows; the next sign-in registers again", "file", id)
}

// writeSealed writes an encrypted file in dir atomically, readable only by this computer's user.
func writeSealed(dir, id, sealed string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".sealed-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil && !errors.Is(err, errors.ErrUnsupported) {
		tmp.Close()
		return err
	}
	if _, err := tmp.WriteString(sealed); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, id+".json"))
}
