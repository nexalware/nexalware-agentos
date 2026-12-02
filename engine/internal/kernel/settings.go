package kernel

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"reflect"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/nexalware/agentos/engine/internal/dotenv"
)

// DefaultListen is where the engine listens unless told otherwise.
const DefaultListen = "unix:.nexalware/engine.sock"

// Files locates the engine's settings.
//
// Fields:
//
//	Config: nexalware.toml; it may be missing.
//	Env: The .env file; it may be missing.
//	Listen: Overrides engine.listen when set, e.g. from a command-line flag.
//	Base: Variables set before the engine started; they win over the .env file.
type Files struct {
	Config string
	Env    string
	Listen string
	Base   map[string]string
}

// EngineSettings is the [engine] section of nexalware.toml.
type EngineSettings struct {
	Listen   string `toml:"listen"`
	TokenEnv string `toml:"token_env"`
}

// Snapshot is one reading of the settings files: the kernel's own settings and each module's section.
type Snapshot struct {
	Listen   string
	Token    string
	Getenv   func(string) string
	sections map[string]any
}

// Section returns a module's decoded settings.
func (s Snapshot) Section(module string) any {
	return s.sections[module]
}

// ReadSettings reads .env and nexalware.toml, decoding each module's section into its own type.
// A section no module owns, or a setting no section has, is an error.
func ReadSettings(files Files, modules []Module) (Snapshot, error) {
	fromFile := map[string]string{}
	if f, err := os.Open(files.Env); err == nil {
		fromFile, err = dotenv.Parse(f)
		f.Close()
		if err != nil {
			return Snapshot{}, errors.New(files.Env + ": " + err.Error())
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return Snapshot{}, err
	}
	getenv := func(name string) string {
		if value, ok := files.Base[name]; ok {
			return value
		}
		return fromFile[name]
	}

	data, err := os.ReadFile(files.Config)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Snapshot{}, fmt.Errorf("cannot read %s: %w", files.Config, err)
	}
	engine, sections, err := decode(files.Config, data, modules)
	if err != nil {
		return Snapshot{}, err
	}

	snap := Snapshot{Listen: or(files.Listen, or(engine.Listen, DefaultListen)), Getenv: getenv, sections: sections}
	if snap.Token, err = Secret(getenv, or(engine.TokenEnv, "NEXALWARE_ENGINE_TOKEN")); err != nil {
		return Snapshot{}, err
	}
	if err := checkListen(snap.Listen, snap.Token); err != nil {
		return Snapshot{}, err
	}
	return snap, nil
}

// decode parses nexalware.toml in one strict pass into a document type built from the
// kernel's section and every module's, so errors point at the right line.
func decode(path string, data []byte, modules []Module) (EngineSettings, map[string]any, error) {
	fields := []reflect.StructField{{Name: "Engine", Type: reflect.TypeFor[EngineSettings](), Tag: `toml:"engine"`}}
	targets := map[string]any{}
	var owners []string
	for _, m := range modules {
		target := m.Settings()
		if target == nil {
			continue
		}
		if m.Name() == "engine" || m.Name() == "drivers" {
			return EngineSettings{}, nil, fmt.Errorf("module name %q is reserved", m.Name())
		}
		fields = append(fields, reflect.StructField{
			Name: fmt.Sprintf("Module%d", len(owners)),
			Type: reflect.TypeOf(target).Elem(),
			Tag:  reflect.StructTag(`toml:"` + m.Name() + `"`),
		})
		targets[m.Name()] = target
		owners = append(owners, m.Name())
	}
	doc := reflect.New(reflect.StructOf(fields))
	decoder := toml.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(doc.Interface()); err != nil {
		var strict *toml.StrictMissingError
		if errors.As(err, &strict) {
			return EngineSettings{}, nil, fmt.Errorf("%s has settings this engine does not know; check the spelling:\n%s",
				path, strict.String())
		}
		return EngineSettings{}, nil, fmt.Errorf("%s is invalid: %w", path, err)
	}
	for i, name := range owners {
		reflect.ValueOf(targets[name]).Elem().Set(doc.Elem().Field(i + 1))
	}
	return doc.Elem().Field(0).Interface().(EngineSettings), targets, nil
}

// Secret reads NAME, or the file named by NAME_FILE.
func Secret(getenv func(string) string, name string) (string, error) {
	if name == "" {
		return "", nil
	}
	if path := getenv(name + "_FILE"); path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("%s_FILE cannot be read", name)
		}
		return strings.TrimSpace(string(data)), nil
	}
	return strings.TrimSpace(getenv(name)), nil
}

// IsLoopback reports whether a host is this machine.
func IsLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// checkListen requires a token whenever the engine listens beyond this machine.
func checkListen(listen, token string) error {
	network, address, ok := strings.Cut(listen, ":")
	if !ok || (network != "unix" && network != "tcp") {
		return errors.New("engine.listen must be unix:<path> or tcp:<host>:<port>")
	}
	if network == "tcp" {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return fmt.Errorf("engine.listen %q is not host:port", address)
		}
		if !IsLoopback(host) && token == "" {
			return errors.New("set NEXALWARE_ENGINE_TOKEN before listening beyond this machine")
		}
	}
	return nil
}

// or returns value unless it is empty, else fallback.
func or(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}
