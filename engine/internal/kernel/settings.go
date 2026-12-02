package kernel

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/nexalware/agentos/engine/internal/dotenv"
	"github.com/nexalware/agentos/engine/internal/driverhost"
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

// DriverSettings is one [drivers.<name>] table: a program the engine starts and supervises.
type DriverSettings struct {
	Kind    string   `toml:"kind"`
	Command []string `toml:"command"`
	Secrets []string `toml:"secrets"`
}

// Snapshot is one reading of the settings files: the kernel's own settings, the drivers and
// each module's section.
type Snapshot struct {
	Listen   string
	Token    string
	Getenv   func(string) string
	Drivers  []driverhost.Spec
	sections map[string]any
}

var (
	driverNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	secretNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
)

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
	engine, drivers, sections, err := decode(files.Config, data, modules)
	if err != nil {
		return Snapshot{}, err
	}
	tokenEnv := or(engine.TokenEnv, "NEXALWARE_ENGINE_TOKEN")

	snap := Snapshot{Listen: or(files.Listen, or(engine.Listen, DefaultListen)), Getenv: getenv, sections: sections}
	if snap.Token, err = Secret(getenv, tokenEnv); err != nil {
		return Snapshot{}, err
	}
	if snap.Drivers, err = resolveDrivers(files.Config, drivers, getenv, tokenEnv); err != nil {
		return Snapshot{}, err
	}
	if err := checkListen(snap.Listen, snap.Token); err != nil {
		return Snapshot{}, err
	}
	return snap, nil
}

// decode parses nexalware.toml in one strict pass into a document type built from the
// kernel's sections and every module's, so errors point at the right line.
func decode(path string, data []byte, modules []Module) (EngineSettings, map[string]DriverSettings, map[string]any, error) {
	fields := []reflect.StructField{
		{Name: "Engine", Type: reflect.TypeFor[EngineSettings](), Tag: `toml:"engine"`},
		{Name: "Drivers", Type: reflect.TypeFor[map[string]DriverSettings](), Tag: `toml:"drivers"`},
	}
	targets := map[string]any{}
	var owners []string
	for _, m := range modules {
		target := m.Settings()
		if target == nil {
			continue
		}
		if m.Name() == "engine" || m.Name() == "drivers" {
			return EngineSettings{}, nil, nil, fmt.Errorf("module name %q is reserved", m.Name())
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
			return EngineSettings{}, nil, nil, fmt.Errorf("%s has settings this engine does not know; check the spelling:\n%s",
				path, strict.String())
		}
		return EngineSettings{}, nil, nil, fmt.Errorf("%s is invalid: %w", path, err)
	}
	for i, name := range owners {
		reflect.ValueOf(targets[name]).Elem().Set(doc.Elem().Field(i + 2))
	}
	return doc.Elem().Field(0).Interface().(EngineSettings),
		doc.Elem().Field(1).Interface().(map[string]DriverSettings), targets, nil
}

// resolveDrivers validates the [drivers] tables and reads each driver's secrets. A relative
// program path is taken from the directory of nexalware.toml, where drivers also run.
func resolveDrivers(config string, drivers map[string]DriverSettings, getenv func(string) string, tokenEnv string) ([]driverhost.Spec, error) {
	dir, err := filepath.Abs(filepath.Dir(config))
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(drivers))
	for name := range drivers {
		names = append(names, name)
	}
	slices.Sort(names)
	specs := make([]driverhost.Spec, 0, len(names))
	for _, name := range names {
		ds := drivers[name]
		where := "drivers." + name
		switch {
		case !driverNamePattern.MatchString(name):
			return nil, fmt.Errorf("%s: a driver name must be 1-32 lowercase letters, digits or -, starting with a letter or digit", where)
		case name == "nexalware":
			return nil, fmt.Errorf("%s: the name %q is reserved", where, name)
		case !slices.Contains(driverhost.Kinds, ds.Kind):
			return nil, fmt.Errorf("%s: kind must be one of %s", where, strings.Join(driverhost.Kinds, ", "))
		case len(ds.Command) == 0 || ds.Command[0] == "":
			return nil, fmt.Errorf("%s: command must name the driver program, e.g. [\"./drivers/%s\"]", where, name)
		}
		command := slices.Clone(ds.Command)
		if !filepath.IsAbs(command[0]) && strings.ContainsAny(command[0], `/\`) {
			command[0] = filepath.Join(dir, command[0])
		}
		spec := driverhost.Spec{Name: name, Kind: ds.Kind, Command: command, Dir: dir, Secrets: map[string]string{}}
		for _, secret := range ds.Secrets {
			switch {
			case !secretNamePattern.MatchString(secret):
				return nil, fmt.Errorf("%s: secret %q is not a variable name", where, secret)
			case secret == tokenEnv || secret == tokenEnv+"_FILE" || secret == driverhost.SocketEnv:
				return nil, fmt.Errorf("%s: %s is never passed to drivers", where, secret)
			}
			value, err := Secret(getenv, secret)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", where, err)
			}
			if value == "" {
				spec.Missing = append(spec.Missing, secret)
				continue
			}
			spec.Secrets[secret] = value
		}
		specs = append(specs, spec)
	}
	return specs, nil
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
