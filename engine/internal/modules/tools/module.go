// Package tools is the engine's toolbox: built-in tools that agents use, such as files and web_fetch,
// and the owner's permission rules for every tool.
package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/nexalware/nexalware-agentos/engine/internal/driverhost"
	"github.com/nexalware/nexalware-agentos/engine/internal/kernel"
	"github.com/nexalware/nexalware-agentos/engine/internal/oauth"
)

const moduleName = "tools"

// Touches lists what a tool can touch; the owner's rules name these.
var Touches = []string{"files", "network", "screen", "clipboard", "commands", "money", "messages", "mcp"}

// defaultAskFirst is what asks first when the owner says nothing.
var defaultAskFirst = []string{"screen", "clipboard", "money", "messages"}

// Settings is the [tools] section of nexalware.toml.
//
// Fields:
//
//	Permissions: The owner's rules for every tool: built-in, MCP, driver or the developer's own.
type Settings struct {
	Permissions PermissionSettings `toml:"permissions"`
	MCP         MCPSettings        `toml:"mcp"`
}

// MCPSettings is [tools.mcp], the owner's backstop for MCP servers.
//
// Fields:
//
//	Allowed: false turns MCP servers off on this computer; unset means allowed.
//	SignInReturnAddress: Where the browser comes back after signing in to a server; by default a
//	  page the engine serves on this computer. Apps on a server set their own and call FinishSignIn.
type MCPSettings struct {
	Allowed             *bool  `toml:"allowed"`
	SignInReturnAddress string `toml:"sign_in_return_address"`
}

// PermissionSettings is [tools.permissions].
//
// Fields:
//
//	AskFirst: Tools that touch any of these ask the approver before every call; unset means
//	  screen, clipboard, money and messages. Commands and files ask by what each call needs instead.
//	Never: Tools that touch any of these are refused before a run starts.
//	AgentsCanOnlyUse: When set, agents can never read or change files outside these folders, even
//	  if someone says yes; temporary folders stay usable.
type PermissionSettings struct {
	AskFirst         *[]string `toml:"ask_first"`
	Never            []string  `toml:"never"`
	AgentsCanOnlyUse []string  `toml:"agents_can_only_use"`
}

// Policy is the owner's rules as they are now.
//
// Fields:
//
//	AskFirst, Never: What tools may touch only with approval, and not at all.
//	Limit: The folders agents can only use, with links followed; empty means no limit.
//	ReturnAddress: Where the browser comes back after signing in; empty means the engine's own page.
type Policy struct {
	AskFirst      []string
	Never         []string
	Limit         []string
	ReturnAddress string
}

// Module holds the owner's rules and builds built-in tools for agents.
//
// Fields:
//
//	dataDir: The engine's own folder, which agents may never change; deleted files go to its trash.
//	box: How this computer keeps commands inside their folders, a sandboxKind.
//	scratch: Folders where agents may change anything; nil means the computer's temporary folders.
//	saved: Held while the saved "always" answers are changed.
//	pool: Open connections to MCP servers.
//	signIns: Sign-ins to MCP servers waiting for the person, and the page the browser comes back to.
//	env, log: How to read .env, and the module's logger, as the engine gave them.
//	drivers: The tool drivers in nexalware.toml, running or not.
//	talks: What the person allowed in each conversation, for its later tasks.
//	records: Screen recordings going on in the background, which outlive the task that started them.
type Module struct {
	policy  atomic.Pointer[Policy]
	dataDir string
	box     atomic.Int32
	scratch *[]string
	saved   sync.Mutex
	pool    mcpPool
	signIns signIns
	env     atomic.Value
	log     atomic.Value
	drivers atomic.Pointer[[]*driverhost.Driver]
	talks   conversations
	records recordings
}

// NewModule creates the toolbox with the default rules.
func NewModule() *Module {
	dir, _ := filepath.Abs(".nexalware")
	m := &Module{dataDir: dir}
	if runtime.GOOS == "windows" {
		m.box.Store(int32(noSandbox))
		go m.checkContainer()
	} else {
		m.box.Store(int32(detectSandbox()))
	}
	m.policy.Store(&Policy{AskFirst: defaultAskFirst})
	return m
}

// checkContainer turns Windows' AppContainer sandbox on once a command was seen working in it. The
// check runs while the engine starts, so starting never waits for it; until then every command asks.
func (m *Module) checkContainer() {
	if containerWorks() {
		m.box.CompareAndSwap(int32(noSandbox), int32(appContainer))
	}
}

// SetDataDir sets the engine's own folder, which agents may never change and where deleted files go;
// by default .nexalware in the folder the engine runs in.
func (m *Module) SetDataDir(dir string) {
	m.dataDir = dir
}

// EngineFolder returns the engine's own folder.
func (m *Module) EngineFolder() string {
	return m.dataDir
}

// SetScratch sets the folders where agents may change anything without asking; by default the
// computer's temporary folders. Tests that run in temporary folders set none.
func (m *Module) SetScratch(folders ...string) {
	m.scratch = &folders
}

// Name returns "tools", which is also its nexalware.toml section.
func (m *Module) Name() string {
	return moduleName
}

// Settings returns an empty [tools] section to decode into.
func (m *Module) Settings() any {
	return &Settings{}
}

// Start applies the settings.
func (m *Module) Start(_ context.Context, env kernel.Env) error {
	return m.Reload(env)
}

// Reload checks and applies new settings; open runs keep the rules they started with.
func (m *Module) Reload(env kernel.Env) error {
	s, _ := env.Settings.(*Settings)
	if s == nil {
		s = &Settings{}
	}
	p, err := policyOf(*s)
	if err != nil {
		return err
	}
	m.policy.Store(p)
	drivers := slices.Clone(env.Drivers)
	m.drivers.Store(&drivers)
	if env.Getenv != nil {
		m.env.Store(env.Getenv)
	}
	if env.Log != nil {
		m.log.Store(env.Log)
	}
	return nil
}

// policyOf checks the settings and resolves the owner's folders.
func policyOf(s Settings) (*Policy, error) {
	p := &Policy{AskFirst: defaultAskFirst, Never: s.Permissions.Never, ReturnAddress: s.MCP.SignInReturnAddress}
	if s.MCP.Allowed != nil && !*s.MCP.Allowed && !slices.Contains(p.Never, mcpTouch) {
		p.Never = append(slices.Clone(p.Never), mcpTouch)
	}
	if p.ReturnAddress != "" {
		if _, err := oauth.CheckURL(p.ReturnAddress); err != nil {
			return nil, fmt.Errorf("tools.mcp.sign_in_return_address: %w", err)
		}
	}
	if s.Permissions.AskFirst != nil {
		p.AskFirst = *s.Permissions.AskFirst
	}
	for _, list := range []struct {
		key   string
		names []string
	}{{"tools.permissions.ask_first", p.AskFirst}, {"tools.permissions.never", p.Never}} {
		for _, name := range list.names {
			if !slices.Contains(Touches, name) {
				return nil, fmt.Errorf("%s: unknown %q; use any of %v", list.key, name, Touches)
			}
		}
	}
	for _, folder := range s.Permissions.AgentsCanOnlyUse {
		real, err := realFolder(folder)
		if err != nil {
			return nil, fmt.Errorf("tools.permissions.agents_can_only_use: %w", err)
		}
		p.Limit = append(p.Limit, real)
	}
	return p, nil
}

// realFolder expands ~ and follows links in a folder the owner named, which must exist.
func realFolder(folder string) (string, error) {
	name := folder
	if name == "~" || strings.HasPrefix(name, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("%s: this computer has no home folder", folder)
		}
		name = filepath.Join(home, name[1:])
	}
	if !filepath.IsAbs(name) {
		return "", fmt.Errorf("%s: write the whole path, e.g. ~/projects", folder)
	}
	real, err := filepath.EvalSymlinks(name)
	if err != nil {
		return "", fmt.Errorf("%s does not exist", folder)
	}
	if info, err := os.Stat(real); err != nil || !info.IsDir() {
		return "", fmt.Errorf("%s is not a folder", folder)
	}
	return real, nil
}

// Policy returns the owner's rules as they are now.
func (m *Module) Policy() Policy {
	return *m.policy.Load()
}

// Health is always ready.
func (m *Module) Health() kernel.Health {
	return kernel.Health{State: kernel.Ready}
}

// Stop closes every MCP server it started or connected to.
func (m *Module) Stop(context.Context) error {
	m.records.stopAll()
	m.pool.closeAll()
	m.stopPage()
	return nil
}
