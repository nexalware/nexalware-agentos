package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	defaultCommandTime = 2 * time.Minute
	maxCommandTime     = 10 * time.Minute
	maxJobs            = 4
	maxWait            = 30 * time.Second
	commandOutputChars = 40_000
	jobBufferBytes     = 256 << 10
	maxWriteFolders    = 8
	outputGrace        = 2 * time.Second
)

// sandboxKind is how this computer keeps commands inside their folders.
type sandboxKind int

// The sandboxes the engine knows.
const (
	noSandbox sandboxKind = iota
	seatbelt
	bubblewrap
	appContainer
)

// detectSandbox finds the sandbox this computer offers: macOS's own, bubblewrap on Linux when it is
// installed and allowed to run, or an AppContainer on Windows when commands work in it.
func detectSandbox() sandboxKind {
	switch runtime.GOOS {
	case "darwin":
		if _, err := os.Stat("/usr/bin/sandbox-exec"); err == nil {
			return seatbelt
		}
	case "linux":
		if bwrapWorks() {
			return bubblewrap
		}
	case "windows":
		if containerWorks() {
			return appContainer
		}
	}
	return noSandbox
}

var (
	separators  = regexp.MustCompile(`\|\||&&|[;|&\n()` + "`" + `]|\$\(`)
	assignment  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
	secretEnv   = regexp.MustCompile(`(?i)(KEY|TOKEN|SECRET|PASSW|CREDENTIAL|AUTH|COOKIE|SESSION|PRIVATE)`)
	wrappers    = []string{"env", "time", "nice", "nohup", "command", "builtin", "exec", "xargs", "timeout", "caffeinate"}
	admins      = []string{"sudo", "doas", "su", "pkexec", "runas", "gsudo"}
	deleters    = []string{"rm", "rmdir", "unlink", "shred", "srm", "trash", "del", "erase", "rd", "remove-item", "ri"}
	installVerb = map[string][]string{
		"brew": {"install", "reinstall", "upgrade", "tap"}, "pip": {"install"}, "pip3": {"install"}, "pipx": {"install"},
		"uv": {"add", "pip", "tool"}, "npm": {"install", "i", "add", "ci"}, "yarn": {"add", "install"}, "pnpm": {"add", "install", "i"},
		"bun": {"add", "install", "i"}, "gem": {"install"}, "cargo": {"install", "add"}, "go": {"install", "get"},
		"apt": {"install"}, "apt-get": {"install"}, "dnf": {"install"}, "yum": {"install"}, "pacman": {"-s", "-sy", "-syu"},
		"zypper": {"install", "in"}, "apk": {"add"}, "winget": {"install"}, "choco": {"install"}, "scoop": {"install"},
		"port": {"install"}, "conda": {"install"}, "mamba": {"install"}, "poetry": {"add", "install"}, "composer": {"require", "install"},
		"snap": {"install"}, "flatpak": {"install"}, "npx": {}, "pnpx": {}, "bunx": {},
	}
)

// command is one command the model asked for, with what it needs.
type command struct {
	Command      string   `json:"command"`
	Folder       string   `json:"folder"`
	Timeout      float64  `json:"timeout_seconds"`
	Network      bool     `json:"network"`
	WriteFolders []string `json:"write_folders"`
}

// terminal is the command tools of one run.
type terminal struct {
	s     *Session
	shell []string
}

// commandParams are the parameters every way of running a command shares.
const commandParams = `"command":{"type":"string","minLength":1,"maxLength":16384,"description":"The command line, as typed in the shell."},` +
	`"folder":{"type":"string","maxLength":4096,"description":"Where to run it; the starting folder when left out."},` +
	`"network":{"type":"boolean","description":"The command needs the internet. The person is asked the first time."},` +
	`"write_folders":{"type":"array","maxItems":8,"items":{"type":"string","maxLength":4096},` +
	`"description":"Folders outside the starting folder that the command must change. The person is asked the first time."}`

// terminalTools makes the command tools of a session.
func terminalTools(s *Session) []Tool {
	t := &terminal{s: s, shell: shellOf()}
	rules := "It runs in " + strings.Join(t.shell[:1], "") + " on this computer, without a terminal for input, so use options that never ask questions (e.g. -y). " +
		"Its environment holds no keys or passwords. Install what is missing the usual way for this computer; put Python packages in the " +
		"project's virtual environment, not the system's. Never use sudo. For a program the tools need, use install_program; for " +
		"anything else that needs an administrator, give the person the exact steps, ask them to tell you when they are done, then check."
	if s.boxed() != noSandbox {
		rules += " It may change files only in the starting folder " + s.Start() + " and temporary folders, and has no internet, unless you set " +
			"write_folders or network; then the person is asked first. Deleting files and installing programs ask first too."
	} else {
		rules += " This computer has no sandbox for commands, so the person is asked before each command."
		if runtime.GOOS == "linux" {
			rules += " Offer the person once to install bubblewrap with install_program, so commands run in a sandbox and ask less often."
		}
	}
	return []Tool{
		installTool(s),
		{Name: "run_command", Touches: "commands", Changes: true, Timeout: maxCommandTime, Run: t.run, Needs: t.needs,
			Description: "Runs a command in this computer's shell and returns its output and exit code. Use it for anything a person " +
				"would do in a terminal: run programs, build and test code, use git, convert files, write and run scripts. " +
				"Other agents of the task wait while it runs, so use start_command for servers and watchers. " + rules,
			Parameters: `{"type":"object","properties":{` + commandParams + `,` +
				`"timeout_seconds":{"type":"number","minimum":1,"maximum":600,"description":"Stop it after this long; 120 when left out."}},` +
				`"required":["command"],"additionalProperties":false}`},
		{Name: "start_command", Touches: "commands", Changes: true, Run: t.start, Needs: t.needs,
			Description: "Starts a command that keeps running, such as a server, a watcher or a long build, and returns its id at once. " +
				"Read its output with command_output and stop it with stop_command; it stops when the task ends. " + rules,
			Parameters: `{"type":"object","properties":{` + commandParams + `},"required":["command"],"additionalProperties":false}`},
		{Name: "command_output", Touches: "commands", Run: t.output, Timeout: maxWait + 5*time.Second,
			Description: "Returns what a command started with start_command printed since the last look, and whether it is still running.",
			Parameters: `{"type":"object","properties":{"id":{"type":"string","minLength":1,"maxLength":64},` +
				`"wait_seconds":{"type":"number","minimum":0,"maximum":30,"description":"Wait up to this long for it to finish first."}},` +
				`"required":["id"],"additionalProperties":false}`},
		{Name: "stop_command", Touches: "commands", Run: t.stopJob,
			Description: "Stops a command started with start_command and returns its last output.",
			Parameters:  `{"type":"object","properties":{"id":{"type":"string","minLength":1,"maxLength":64}},"required":["id"],"additionalProperties":false}`},
	}
}

// shellName names the shell commands run in for the model, with what it must know to write them.
func shellName() string {
	if runtime.GOOS == "windows" {
		return "Windows PowerShell 5.1 (join commands with ; since && and || do not work in it; " +
			"write text files with Set-Content -Encoding utf8, since > writes UTF-16)"
	}
	return filepath.Base(shellOf()[0])
}

// shellOf picks the shell commands run in: the person's zsh or bash, PowerShell on Windows.
func shellOf() []string {
	if runtime.GOOS == "windows" {
		return []string{"powershell.exe", "-NoProfile", "-NonInteractive", "-Command"}
	}
	if sh := os.Getenv("SHELL"); slices.Contains([]string{"zsh", "bash"}, filepath.Base(sh)) {
		return []string{sh, "-c"}
	}
	for _, sh := range []string{"/bin/bash", "/bin/zsh"} {
		if _, err := os.Stat(sh); err == nil {
			return []string{sh, "-c"}
		}
	}
	return []string{"/bin/sh", "-c"}
}

// programs splits a command line into its parts and returns the program and words of each.
func programs(line string) [][]string {
	var out [][]string
	for _, part := range separators.Split(line, -1) {
		words := strings.Fields(part)
		for len(words) > 0 && (assignment.MatchString(words[0]) || slices.Contains(wrappers, strings.ToLower(filepath.Base(words[0])))) {
			words = words[1:]
			for len(words) > 0 && strings.HasPrefix(words[0], "-") {
				words = words[1:]
			}
		}
		if len(words) > 0 {
			words[0] = strings.ToLower(strings.TrimSuffix(filepath.Base(words[0]), ".exe"))
			out = append(out, words)
		}
	}
	return out
}

// kinds reads what a command line does that asks first: deleting, installing, or acting as an
// administrator, which the engine never does.
func kinds(line string) (deletes, installs bool, admin string) {
	for _, words := range programs(line) {
		name := words[0]
		switch {
		case slices.Contains(admins, name):
			return false, false, name
		case (name == "start-process" || name == "saps" || name == "start") && slices.ContainsFunc(words, func(w string) bool { return strings.EqualFold(w, "runas") }):
			return false, false, "Start-Process -Verb RunAs"
		case slices.Contains(deleters, name):
			deletes = true
		case name == "git" && slices.Contains(words, "clean"):
			deletes = true
		case name == "find" && slices.Contains(words, "-delete"):
			deletes = true
		case name == "python" || name == "python3":
			if len(words) > 3 && words[1] == "-m" && words[2] == "pip" && words[3] == "install" {
				installs = true
			}
		}
		if verbs, ok := installVerb[name]; ok {
			if len(verbs) == 0 || len(words) > 1 && slices.Contains(verbs, strings.ToLower(words[1])) {
				installs = true
			}
		}
	}
	return deletes, installs, admin
}

// prepare reads a command call: where it runs and the folders it asks to change.
func (t *terminal) prepare(arguments json.RawMessage) (command, string, error) {
	var c command
	_ = json.Unmarshal(arguments, &c)
	c.Command = strings.TrimSpace(c.Command)
	if c.Command == "" {
		return c, "", errors.New("command is empty")
	}
	if len(c.WriteFolders) > maxWriteFolders {
		return c, "", fmt.Errorf("name at most %d write_folders", maxWriteFolders)
	}
	shown, real := t.s.resolve(c.Folder)
	if info, err := os.Stat(real); err != nil || !info.IsDir() {
		return c, "", fmt.Errorf("%s is not a folder on this computer", t.s.tilde(shown))
	}
	if t.s.engineFile(real) {
		return c, "", errors.New("commands may not run inside the engine's own folder")
	}
	if t.s.outside(real) {
		return c, "", t.s.refuseOutside(shown)
	}
	return c, real, nil
}

// needs is what running a command needs the person to allow.
func (t *terminal) needs(arguments json.RawMessage) ([]Need, error) {
	c, folder, err := t.prepare(arguments)
	if err != nil {
		return nil, err
	}
	deletes, installs, admin := kinds(c.Command)
	if admin != "" {
		return nil, fmt.Errorf("this needs an administrator (%s), and the engine never acts as one or types passwords. "+
			"Show the person the exact command and ask them to run it themselves, then carry on", admin)
	}
	full := "`" + clip(c.Command, 300) + "`"
	said := false
	shown := func(again string) string {
		if said {
			return again
		}
		said = true
		return full
	}
	var needs []Need
	if t.s.boxed() == noSandbox {
		needs = append(needs, Need{Kind: NeedCommand, Place: programs(c.Command)[0][0], Words: "run " + shown("it") + " in " + t.s.tilde(folder)})
	}
	if installs {
		words := "install software with " + shown("this command")
		if what, with := installing(c.Command); with != "" {
			words = "install " + what + " with " + with + " (" + shown("this command") + ")"
		}
		needs = append(needs, Need{Kind: NeedInstall, Words: words + "; it runs outside the sandbox, with the internet"})
	}
	if deletes {
		needs = append(needs, Need{Kind: NeedDelete, Place: folder, Words: "run " + shown("it") + " in " + t.s.tilde(folder) + ", which deletes files"})
	}
	if t.s.boxed() != noSandbox && t.s.free && t.s.webRead() {
		needs = append(needs, t.s.afterWeb("run "+shown("it")+" in "+t.s.tilde(folder)))
	}
	if c.Network && !installs && t.s.boxed() != noSandbox {
		words := "let it use the internet"
		if !said {
			words = "let commands use the internet, starting with " + shown("")
		}
		needs = append(needs, Need{Kind: NeedNetwork, Place: "internet", Words: words})
	}
	for _, name := range c.WriteFolders {
		n, err := t.folderNeed(name)
		if err != nil {
			return nil, err
		}
		if n != nil {
			needs = append(needs, *n)
		}
	}
	return needs, nil
}

// folderNeed is what letting commands change a folder needs, or nil when they already may.
func (t *terminal) folderNeed(name string) (*Need, error) {
	shown, real := t.s.resolve(name)
	words := "let commands change files in " + t.s.tilde(shown)
	switch {
	case t.s.engineFile(real):
		return nil, fmt.Errorf("%s belongs to the engine, so commands may not change it", t.s.tilde(shown))
	case filepath.Dir(real) == real || real == t.s.home:
		return nil, fmt.Errorf("%s is too wide; name a folder inside it", t.s.tilde(shown))
	case t.s.outside(real):
		return nil, t.s.refuseOutside(shown)
	case t.s.secret(real):
		return &Need{Kind: NeedSecret, Place: real, Words: words + ", which holds keys or passwords"}, nil
	case t.s.inSystem(real):
		return &Need{Kind: NeedSystem, Place: real, Words: words + ", a system folder"}, nil
	case t.s.inTemp(real) || t.s.free && inside(t.s.start, real):
		return nil, nil
	}
	return &Need{Kind: NeedChange, Place: real, Words: words}, nil
}

// launch checks a command as it runs and makes it ready to start, inside the sandbox unless it installs.
func (t *terminal) launch(ctx context.Context, arguments json.RawMessage) (*exec.Cmd, command, error) {
	c, folder, err := t.prepare(arguments)
	if err != nil {
		return nil, c, err
	}
	needs, err := t.needs(arguments)
	if err != nil {
		return nil, c, err
	}
	if err := t.s.allowed(ctx, needs); err != nil {
		return nil, c, err
	}
	if q := t.s.refusedBefore(append(questions(c.Command), t.s.privateIn(c.Command)...)); q != nil {
		return nil, c, fmt.Errorf("not run: %s", refusedNote(*q))
	}
	showChange(ctx, Change{Action: "ran", Path: clip(c.Command, 500)})
	_, installs, _ := kinds(c.Command)
	args := append(slices.Clone(t.shell), c.Command)
	var extraEnv []string
	if t.s.boxed() != noSandbox && !installs {
		writable := t.s.changeFolders()
		for _, name := range c.WriteFolders {
			_, real := t.s.resolve(name)
			writable = append(writable, real)
		}
		network := t.s.networkAllowed() || c.Network && approved(ctx)
		switch t.s.boxed() {
		case appContainer:
			contained, env, err := t.containerArgs(args, writable, folder, network)
			if err != nil {
				return nil, c, err
			}
			args, extraEnv = contained, env
		case bubblewrap:
			args = append(t.bwrap(writable, network, folder), args...)
		default:
			profile, err := t.profile(writable, network)
			if err != nil {
				return nil, c, err
			}
			args = append([]string{"/usr/bin/sandbox-exec", "-p", profile}, args...)
		}
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = folder
	cmd.Env = append(cleanEnvironment(), extraEnv...)
	cmd.Stdin = nil
	cmd.WaitDelay = outputGrace
	detach(cmd)
	return cmd, c, nil
}

// profile writes the macOS sandbox rules for one command: change only these folders, never the
// engine's files or keys, read no secrets, and use the internet only when allowed.
func (t *terminal) profile(writable []string, network bool) (string, error) {
	quote := func(p string) (string, error) {
		if strings.ContainsAny(p, "\"\\\n") {
			return "", fmt.Errorf("the folder %s has characters the sandbox cannot use", t.s.tilde(p))
		}
		return `"` + p + `"`, nil
	}
	var b strings.Builder
	b.WriteString("(version 1)\n(allow default)\n")
	if folders, limited := t.s.usable(); limited && t.s.home != "" && !slices.ContainsFunc(folders, func(f string) bool { return inside(f, t.s.home) }) {
		if err := t.homeReads(&b, quote, folders); err != nil {
			return "", err
		}
	}
	b.WriteString("(deny file-write*)\n(allow file-write* (regex #\"^/dev/\")")
	caches := []string{"Library/Caches", ".cache", "go/pkg", ".npm", ".cargo/registry", ".gradle/caches", "Library/Developer/Xcode/DerivedData"}
	for _, c := range caches {
		if t.s.home != "" {
			writable = append(writable, filepath.Join(t.s.home, c))
		}
	}
	for _, w := range writable {
		q, err := quote(w)
		if err != nil {
			return "", err
		}
		b.WriteString(" (subpath " + q + ")")
	}
	b.WriteString(")\n(deny file-write* (regex #\"/\\.nexalware(/|$)\") (regex #\"/nexalware\\.toml$\") (regex #\"/\\.env(\\.[^/]*)?$\")")
	if t.s.engine != "" {
		q, err := quote(t.s.engine)
		if err != nil {
			return "", err
		}
		b.WriteString(" (subpath " + q + ")")
	}
	b.WriteString(")\n(deny file-read* (regex #\"/\\.nexalware/\") (regex #\"/\\.env(\\.(local|production|prod|development|dev|staging|test))?$\")")
	for _, f := range secretFolders {
		b.WriteString(" (regex #\"/\\" + f + "(/|$)\")")
	}
	if t.s.home != "" {
		for _, h := range secretHomes {
			q, err := quote(filepath.Join(t.s.home, h))
			if err != nil {
				return "", err
			}
			b.WriteString(" (subpath " + q + ")")
		}
	}
	b.WriteString(")\n")
	if !network {
		b.WriteString("(deny network-outbound)\n(allow network-outbound (remote unix-socket) (remote ip \"localhost:*\"))\n")
	}
	b.WriteString("(deny network-outbound (remote unix-socket (path-regex #\"/\\.nexalware/\")))\n")
	return b.String(), nil
}

// homeReads keeps commands from reading the home folder outside the folders agents may use, except the
// settings and caches that programs need to start.
func (t *terminal) homeReads(b *strings.Builder, quote func(string) (string, error), folders []string) error {
	home, err := quote(t.s.home)
	if err != nil {
		return err
	}
	b.WriteString("(deny file-read* (subpath " + home + "))\n(allow file-read* (literal " + home + ")")
	b.WriteString(" (regex #\"^" + regexp.QuoteMeta(t.s.home) + "/\\.[^/]+\")")
	b.WriteString(" (regex #\"^" + regexp.QuoteMeta(t.s.home) + "/\\.[^/]+/\")")
	for _, f := range append([]string{"Library/Caches", "Library/Preferences", "Library/Developer", "go"}, folders...) {
		if !filepath.IsAbs(f) {
			f = filepath.Join(t.s.home, f)
		}
		q, err := quote(f)
		if err != nil {
			return err
		}
		b.WriteString(" (subpath " + q + ")")
	}
	b.WriteString(")\n")
	return nil
}

// cleanEnvironment is the engine's environment without anything that looks like a key or password,
// and with settings that stop programs from waiting for a person.
func cleanEnvironment() []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if secretEnv.MatchString(name) || strings.HasPrefix(name, "NEXALWARE_") || strings.HasPrefix(name, "AWS_") || name == "GOOGLE_APPLICATION_CREDENTIALS" {
			continue
		}
		env = append(env, kv)
	}
	return append(env, "TERM=dumb", "NO_COLOR=1", "PAGER=cat", "GIT_PAGER=cat", "GIT_TERMINAL_PROMPT=0",
		"HOMEBREW_NO_AUTO_UPDATE=1", "DEBIAN_FRONTEND=noninteractive", "PIP_NO_INPUT=1", "NEXALWARE_AGENT=1")
}

// run runs a command to the end, or until its time is up, and returns its output.
func (t *terminal) run(ctx context.Context, arguments json.RawMessage) (string, error) {
	cmd, c, err := t.launch(ctx, arguments)
	if err != nil {
		return "", err
	}
	limit := defaultCommandTime
	if c.Timeout > 0 {
		limit = min(time.Duration(c.Timeout*float64(time.Second)), maxCommandTime)
	}
	out := &capped{limit: commandOutputChars}
	cmd.Stdout, cmd.Stderr = out, out
	absent := t.unguarded(cmd.Dir)
	release, err := t.s.alone(ctx)
	if err != nil {
		return "", err
	}
	defer release()
	began := time.Now()
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("the command could not start: %v", err)
	}
	asked := append(questions(c.Command), t.s.privateIn(c.Command)...)
	stopWatching := sync.OnceValue(watchQuestions(ctx, asked))
	defer stopWatching()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	var waitErr error
	ended := ""
	select {
	case waitErr = <-done:
	case <-timer.C:
		kill(cmd)
		<-done
		ended = fmt.Sprintf("it was stopped after %s; use start_command for commands that take longer", limit)
	case <-ctx.Done():
		kill(cmd)
		<-done
		return "", errors.New("the run ended before the command finished, so it was stopped")
	}
	answer := map[string]any{"exit_code": exitCode(cmd, waitErr), "output": out.String(), "seconds": round(time.Since(began).Seconds())}
	if ended != "" {
		answer["stopped"] = ended
	}
	told := stopWatching()
	refused := t.s.osRefused(ctx, asked, out.String())
	answered(ctx, told, refused)
	if refused != "" {
		answer["note"] = refused
	} else if note := removeCreated(absent); note != "" {
		answer["note"] = note
	} else if note := t.hint(out.String(), c); note != "" {
		answer["note"] = note
	}
	return result(answer)
}

// unguarded lists the engine's files and key files that do not exist yet where a command runs:
// bubblewrap and AppContainer rules only cover files that exist, so any of these the command makes is
// removed after it.
func (t *terminal) unguarded(folder string) []string {
	if t.s.boxed() != bubblewrap && t.s.boxed() != appContainer {
		return nil
	}
	var absent []string
	for _, dir := range []string{t.s.start, folder} {
		for _, name := range []string{"nexalware.toml", ".nexalware", ".env"} {
			p := filepath.Join(dir, name)
			if _, err := os.Lstat(p); errors.Is(err, os.ErrNotExist) && !slices.Contains(absent, p) {
				absent = append(absent, p)
			}
		}
	}
	return absent
}

// removeCreated removes the engine's files or key files a command made, and says so.
func removeCreated(absent []string) string {
	var made []string
	for _, p := range absent {
		if _, err := os.Lstat(p); err == nil {
			_ = os.RemoveAll(p)
			made = append(made, filepath.Base(p))
		}
	}
	if len(made) == 0 {
		return ""
	}
	return "The command made " + strings.Join(made, ", ") + ", which belong to the engine or hold keys, so they were removed. " +
		"Agents may not make or change these; tell the person if the task needs them."
}

// hint explains output that shows the sandbox or the missing internet stopped a command.
func (t *terminal) hint(output string, c command) string {
	lower := strings.ToLower(output)
	if adminRefused(lower) {
		return "This needs an administrator, and the engine never acts as one. Show the person the exact command and ask them to run it " +
			"themselves (on Windows in a terminal opened with Run as administrator), then carry on when they say it is done."
	}
	if t.s.boxed() == noSandbox {
		return ""
	}
	switch {
	case strings.Contains(lower, "operation not permitted") || strings.Contains(lower, "read-only file system") ||
		(t.s.boxed() == bubblewrap && strings.Contains(lower, "permission denied")) ||
		(t.s.boxed() == appContainer && (strings.Contains(lower, "access is denied") || strings.Contains(lower, "access to the path"))):
		return "The sandbox may have blocked this. Commands may change files only in " + t.s.Start() + " and temporary folders, " +
			"and never the engine's files or files that hold keys. If the command must change another folder, run it again with " +
			"write_folders; the person will be asked. If it is the operating system refusing, tell the person what was refused."
	case !c.Network && (strings.Contains(lower, "could not resolve") || strings.Contains(lower, "failed to connect") ||
		strings.Contains(lower, "network is unreachable") || strings.Contains(lower, "name or service not known") ||
		strings.Contains(lower, "temporary failure in name resolution") || strings.Contains(lower, "nodename nor servname") ||
		strings.Contains(lower, "no such host is known") || strings.Contains(lower, "unable to connect to the remote server")):
		return "Commands have no internet unless you set network; run it again with network set and the person will be asked."
	}
	return ""
}

// adminRefused reports whether a command's output says it needed an administrator.
func adminRefused(lower string) bool {
	for _, said := range []string{"requires elevation", "run as administrator", "administrator privileges",
		"must be run as root", "are you root?", "permission denied (are you root", "needs to be run as root", "requires root"} {
		if strings.Contains(lower, said) {
			return true
		}
	}
	return false
}

// exitCode reads how a command ended; -1 when it was stopped or never ran.
func exitCode(cmd *exec.Cmd, err error) int {
	if cmd.ProcessState != nil {
		return cmd.ProcessState.ExitCode()
	}
	if err != nil {
		return -1
	}
	return 0
}

// round keeps one decimal place.
func round(v float64) float64 {
	return float64(int(v*10+0.5)) / 10
}

// job is a command running in the background.
type job struct {
	id      string
	command string
	cmd     *exec.Cmd
	out     *ring
	done    chan struct{}
	err     error
	read    int64
	mu      sync.Mutex
}

// stop ends the job's command and waits for it.
func (j *job) stop() {
	select {
	case <-j.done:
	default:
		kill(j.cmd)
		<-j.done
	}
}

// start starts a command in the background.
func (t *terminal) start(ctx context.Context, arguments json.RawMessage) (string, error) {
	t.s.mu.Lock()
	running := 0
	for _, j := range t.s.jobs {
		select {
		case <-j.done:
		default:
			running++
		}
	}
	closed := t.s.closed
	t.s.mu.Unlock()
	if closed {
		return "", errors.New("the task has ended")
	}
	if running >= maxJobs {
		return "", fmt.Errorf("%d commands are already running; stop one with stop_command first", maxJobs)
	}
	cmd, c, err := t.launch(ctx, arguments)
	if err != nil {
		return "", err
	}
	out := &ring{size: jobBufferBytes}
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("the command could not start: %v", err)
	}
	t.s.mu.Lock()
	t.s.jobSeq++
	j := &job{id: fmt.Sprintf("job_%d", t.s.jobSeq), command: c.Command, cmd: cmd, out: out, done: make(chan struct{})}
	t.s.jobs[j.id] = j
	t.s.mu.Unlock()
	absent := t.unguarded(cmd.Dir)
	go func() {
		j.err = cmd.Wait()
		removeCreated(absent)
		close(j.done)
	}()
	return result(map[string]any{"id": j.id, "running": true, "note": "Read its output with command_output."})
}

// find returns a background command by id.
func (t *terminal) find(id string) (*job, error) {
	t.s.mu.Lock()
	defer t.s.mu.Unlock()
	j, ok := t.s.jobs[id]
	if !ok {
		return nil, fmt.Errorf("there is no command %q; start_command returns the id", id)
	}
	return j, nil
}

// output returns what a background command printed since the last look.
func (t *terminal) output(ctx context.Context, arguments json.RawMessage) (string, error) {
	var in struct {
		ID   string  `json:"id"`
		Wait float64 `json:"wait_seconds"`
	}
	_ = json.Unmarshal(arguments, &in)
	j, err := t.find(in.ID)
	if err != nil {
		return "", err
	}
	if in.Wait > 0 {
		timer := time.NewTimer(min(time.Duration(in.Wait*float64(time.Second)), maxWait))
		select {
		case <-j.done:
		case <-timer.C:
		case <-ctx.Done():
		}
		timer.Stop()
	}
	return t.report(j)
}

// stopJob stops a background command.
func (t *terminal) stopJob(_ context.Context, arguments json.RawMessage) (string, error) {
	j, err := t.find(arg(arguments, "id"))
	if err != nil {
		return "", err
	}
	j.stop()
	return t.report(j)
}

// report says what a background command printed since the last look and whether it still runs.
func (t *terminal) report(j *job) (string, error) {
	j.mu.Lock()
	text, next, dropped := j.out.since(j.read, commandOutputChars)
	j.read = next
	j.mu.Unlock()
	answer := map[string]any{"id": j.id, "output": text}
	select {
	case <-j.done:
		answer["running"], answer["exit_code"] = false, exitCode(j.cmd, j.err)
	default:
		answer["running"] = true
	}
	if dropped {
		answer["note"] = "Some earlier output was not kept."
	}
	return result(answer)
}

// capped keeps the start and end of a command's output when it is too long.
type capped struct {
	mu    sync.Mutex
	limit int
	head  []byte
	tail  []byte
	total int
}

// Write keeps the first half of the limit and the most recent half.
func (c *capped) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	written := len(p)
	c.total += written
	half := c.limit / 2
	if room := half - len(c.head); room > 0 {
		n := min(room, len(p))
		c.head = append(c.head, p[:n]...)
		p = p[n:]
	}
	c.tail = append(c.tail, p...)
	if len(c.tail) > half {
		c.tail = c.tail[len(c.tail)-half:]
	}
	return written, nil
}

// String is the output, with a note where the middle was left out.
func (c *capped) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	kept := len(c.head) + len(c.tail)
	if c.total <= kept {
		return strings.ToValidUTF8(string(c.head)+string(c.tail), "")
	}
	return strings.ToValidUTF8(string(c.head), "") + fmt.Sprintf("\n[… %d bytes of output left out …]\n", c.total-kept) +
		strings.ToValidUTF8(string(c.tail), "")
}

// ring keeps the most recent output of a background command.
type ring struct {
	mu    sync.Mutex
	size  int
	data  []byte
	total int64
}

// Write keeps the newest size bytes.
func (r *ring) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.total += int64(len(p))
	r.data = append(r.data, p...)
	if len(r.data) > r.size {
		r.data = r.data[len(r.data)-r.size:]
	}
	return len(p), nil
}

// since returns output written after position from, at most limit bytes of the newest, the position
// to read from next, and whether some was lost.
func (r *ring) since(from int64, limit int) (string, int64, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	first := r.total - int64(len(r.data))
	dropped := from < first
	from = max(from, first)
	chunk := r.data[from-first:]
	if len(chunk) > limit {
		chunk, dropped = chunk[len(chunk)-limit:], true
	}
	return strings.ToValidUTF8(string(chunk), ""), r.total, dropped
}
