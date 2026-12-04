package tools

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/semaphore"
)

// Kinds of access a call can need beyond what its agent already has.
const (
	NeedChange  = "change"
	NeedDelete  = "delete"
	NeedSecret  = "secret"
	NeedSystem  = "system"
	NeedNetwork = "network"
	NeedInstall = "install"
	NeedCommand = "command"
)

// Need is one thing a call needs that the person must allow first.
//
// Fields:
//
//	Kind: One of the Need kinds.
//	Place: The real folder it is about, or the program for NeedCommand; empty for NeedNetwork and NeedInstall.
//	Words: What the person is asked to allow, in plain words, e.g. "change files in ~/Videos".
//	AfterWeb: It is asked because an agent of the run read the web; it can be allowed for the rest of
//	  the run, never always, since an "always" answer stops counting once the web is read.
type Need struct {
	Kind     string
	Place    string
	Words    string
	AfterWeb bool
}

// grant is one thing the person allowed for the rest of the run or conversation, or always.
//
// Fields:
//
//	place: The folder it covers, with the folders inside, or the program or "internet".
//	afterWeb: It was allowed after an agent read the web. Once the web is read, letting commands use
//	  the internet counts only when allowed after it, or always: a page can hide instructions to send
//	  files away. Everything else allowed before still counts.
//	saved: The person allowed it always.
type grant struct {
	place    string
	afterWeb bool
	saved    bool
}

// everyTime reports whether a need is asked about on every call, never allowed for the rest of a run.
func (n Need) everyTime() bool {
	return n.Kind == NeedSecret || n.Kind == NeedSystem || n.Kind == NeedInstall
}

// approvedKey marks a context whose call the person approved.
type approvedKey struct{}

// Approved returns a context for a call the person approved, so it may do what its needs named.
func Approved(ctx context.Context) context.Context {
	return context.WithValue(ctx, approvedKey{}, true)
}

// approved reports whether the person approved this call.
func approved(ctx context.Context) bool {
	v, _ := ctx.Value(approvedKey{}).(bool)
	return v
}

var (
	secretNames   = regexp.MustCompile(`(?i)^(\.env(\..+)?|.+\.(pem|key|p12|pfx|jks|keystore|kdbx|ppk)|id_(rsa|dsa|ecdsa|ed25519)|\.netrc|\.npmrc|\.pypirc|\.git-credentials|\.htpasswd|credentials(\.json)?|.*secrets?\.(json|ya?ml|toml))$`)
	notSecret     = regexp.MustCompile(`(?i)^\.env\.(example|sample|template|dist)$`)
	secretFolders = []string{".ssh", ".aws", ".gnupg", ".kube", ".password-store", ".docker"}
	secretHomes   = []string{"Library/Keychains", ".config/gh", ".local/share/keyrings", "Library/Cookies",
		"Library/Application Support/Google/Chrome", "Library/Application Support/Firefox",
		"Library/Application Support/BraveSoftware", ".mozilla", ".config/google-chrome", ".config/chromium"}
)

// systemFolders are where the operating system and installed programs live.
func systemFolders() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{"/System", "/usr", "/bin", "/sbin", "/etc", "/private/etc", "/private/var/db", "/Library", "/Applications", "/opt", "/cores"}
	case "windows":
		root := os.Getenv("SystemRoot")
		if root == "" {
			root = `C:\Windows`
		}
		return []string{root, os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramData")}
	}
	return []string{"/etc", "/usr", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/boot", "/opt", "/var", "/root", "/sys", "/proc", "/dev", "/snap"}
}

// Session is what one run may touch on this computer: its starting folder, what the person allowed for
// the rest of the run, and its background commands. Every agent and crew agent of the run shares it.
//
// Fields:
//
//	start, shown: The starting folder, with links followed, and as the program gave it.
//	free: Files in the starting folder may be changed without asking; false when it is the home
//	  folder or the whole disk.
//	home: The home folder, with links followed.
//	temp: Temporary folders, where anything may be changed.
//	engine: The engine's own folder, which agents may never change.
//	trash: Where this run's deleted files go.
//	box: How this run keeps commands inside their folders, a sandboxKind; it changes when a sandbox is
//	  installed during the run.
//	module: The toolbox the session came from, told when a sandbox is installed.
//	agent: The name of the program's agent, which "always" answers are saved for.
//	saved: Held while the saved "always" answers are changed.
//	granted: What the person allowed for the rest of the run or conversation, or always, by kind;
//	  folders cover the folders inside. After the web is read, internet use allowed before it, other
//	  than always, asks again.
//	talk: The conversation this run belongs to, which keeps what was allowed for every later task of
//	  it; nil when the run has no thread.
//	jobs: Background commands, stopped when the run ends.
//	refusedOS: What the operating system said no to in this run, so it is not asked again.
//	readWeb: An agent of the run read the web, so changes in the starting folder ask first, and so does
//	  internet use allowed before it was read: pages can hide instructions.
//	lastShot: The size of the last screenshot the model saw, so clicks land where it pointed.
//	limit, limited: The only folders agents of the run may use, when limited: what every list, the
//	  owner's and each tool's can_only_use, has in common.
//	locks: One lock per file being changed, so agents of the run never change a file at the same time.
//	changes: Lets one command run alone, or file changes side by side, so a command of one agent never
//	  changes files while another agent's command or file tool does.
//	user, userSecrets: The run's user and their secrets for MCP servers, kept in memory for this run.
//	signIn: Shows a sign-in link to the person; nil when nobody can be asked.
type Session struct {
	start, shown string
	free         bool
	home         string
	temp         []string
	engine       string
	trash        string
	box          atomic.Int32
	module       *Module
	limit        []string
	limited      bool
	changes      *semaphore.Weighted
	agent        string
	saved        *sync.Mutex

	mu      sync.Mutex
	locks   map[string]*sync.Mutex
	granted map[string][]grant
	talk    *conversation
	jobs    map[string]*job
	jobSeq  int
	closed  bool

	refusedOS map[string]bool
	search    Searcher
	readWeb   bool
	lastShot  shot

	user        string
	userSecrets map[string]string
	signIn      func(SignInAsk) error
}

// SetUser names the run's user and the secrets given for this run only, for MCP servers.
func (s *Session) SetUser(user string, secrets map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.user, s.userSecrets = user, secrets
}

// SetSignIn sets how the run shows a sign-in link to the person; without it, servers that need a
// sign-in explain how to sign in instead.
func (s *Session) SetSignIn(ask func(SignInAsk) error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.signIn = ask
}

// signInAsker returns how the run shows a sign-in link, or nil.
func (s *Session) signInAsker() func(SignInAsk) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.signIn
}

// account returns the run's user and their secrets for this run.
func (s *Session) account() (string, map[string]string) {
	if s == nil {
		return "", nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.user, s.userSecrets
}

// Open starts a session for the program's agent in folder, the folder the program runs in; empty means
// the engine's folder. What the person allowed the agent always is allowed from the start.
func (m *Module) Open(folder, agent string) (*Session, error) {
	if strings.TrimSpace(folder) == "" {
		wd, err := os.Getwd()
		if err != nil {
			return nil, errors.New("the engine cannot tell which folder it runs in")
		}
		folder = wd
	}
	if !filepath.IsAbs(folder) {
		return nil, fmt.Errorf("folder must be an absolute path, not %q", folder)
	}
	real, err := filepath.EvalSymlinks(folder)
	if err != nil {
		return nil, fmt.Errorf("the folder %s does not exist on this computer", folder)
	}
	if info, err := os.Stat(real); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("%s is not a folder", folder)
	}
	s := &Session{start: real, shown: filepath.Clean(folder), engine: m.dataDir,
		changes: semaphore.NewWeighted(everyChange), agent: agent, saved: &m.saved, granted: map[string][]grant{}, jobs: map[string]*job{}, locks: map[string]*sync.Mutex{}, refusedOS: map[string]bool{}}
	s.box.Store(m.box.Load())
	s.module = m
	if home, err := os.UserHomeDir(); err == nil {
		s.home, _ = filepath.EvalSymlinks(home)
	}
	scratch := []string{os.TempDir(), "/tmp"}
	if m.scratch != nil {
		scratch = *m.scratch
	}
	for _, t := range scratch {
		if r, err := filepath.EvalSymlinks(t); err == nil && !slices.Contains(s.temp, r) {
			s.temp = append(s.temp, r)
		}
	}
	s.free = filepath.Dir(real) != real && real != s.home && !s.inSystem(real)
	if owner := m.Policy().Limit; len(owner) > 0 {
		s.narrow(owner)
		if s.outside(real) {
			return nil, fmt.Errorf("this program runs in %s, which is outside the folders agents can use on this computer "+
				"(agents_can_only_use in nexalware.toml)", s.tilde(s.shown))
		}
	}
	if m.dataDir != "" {
		_, s.engine = s.resolve(m.dataDir)
		saved, err := LoadSaved(s.engine)
		if err != nil {
			return nil, err
		}
		for _, v := range saved {
			if v.Agent == agent && CanSave([]Need{{Kind: v.Kind}}) {
				s.granted[v.Kind] = append(s.granted[v.Kind], grant{place: v.Place, saved: true})
			}
		}
	}
	suffix := make([]byte, 4)
	_, _ = rand.Read(suffix)
	s.trash = filepath.Join(m.dataDir, "trash", time.Now().Format("2006-01-02-150405")+"-"+hex.EncodeToString(suffix))
	return s, nil
}

// Close stops the run's background commands.
func (s *Session) Close() {
	s.mu.Lock()
	s.closed = true
	jobs := make([]*job, 0, len(s.jobs))
	for _, j := range s.jobs {
		jobs = append(jobs, j)
	}
	s.mu.Unlock()
	for _, j := range jobs {
		j.stop()
	}
}

// Start is the starting folder as the model sees it, e.g. ~/project.
func (s *Session) Start() string {
	return s.tilde(s.shown)
}

// Missing returns the needs the person has not allowed for the rest of the run. A need allowed only
// before an agent of the run read the web is returned too, saying so.
func (s *Session) Missing(needs []Need) []Need {
	s.mu.Lock()
	defer s.mu.Unlock()
	var missing []Need
	for _, n := range needs {
		if !n.everyTime() && s.covered(n) {
			continue
		}
		if !n.everyTime() && !n.AfterWeb && s.readWeb && s.coveredBefore(n) {
			n.AfterWeb = true
			n.Words += " (allowed earlier, but it has read the web since, so this asks again)"
		}
		missing = append(missing, n)
	}
	return missing
}

// Grant allows needs for the rest of the run; needs asked about every time are skipped.
func (s *Session) Grant(needs []Need) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, n := range needs {
		if !n.everyTime() && !s.covered(n) {
			g := grant{place: n.Place, afterWeb: s.readWeb}
			s.granted[n.Kind] = append(s.granted[n.Kind], g)
			if s.talk != nil {
				s.module.talks.keep(s.talk, n.Kind, g)
			}
		}
	}
}

// allowedNow lists the places allowed for kind that count now: all of them, except that once the web
// was read, internet use counts only when allowed after it or always; s.mu is held.
func (s *Session) allowedNow(kind string) []string {
	var places []string
	for _, g := range s.granted[kind] {
		if !s.readWeb || g.afterWeb || g.saved || kind != NeedNetwork {
			places = append(places, g.place)
		}
	}
	return places
}

// covers reports whether an allowed place covers a need.
func covers(place string, n Need) bool {
	if n.Kind == NeedChange || n.Kind == NeedDelete {
		return inside(place, n.Place)
	}
	return place == n.Place
}

// covered reports whether a need is allowed for the rest of the run, as things stand now; s.mu is held.
func (s *Session) covered(n Need) bool {
	return slices.ContainsFunc(s.allowedNow(n.Kind), func(place string) bool { return covers(place, n) })
}

// coveredBefore reports whether a need was allowed before the web was read; s.mu is held.
func (s *Session) coveredBefore(n Need) bool {
	return slices.ContainsFunc(s.granted[n.Kind], func(g grant) bool { return !g.afterWeb && covers(g.place, n) })
}

// grantedFolder returns the folder allowed for kind that holds path, or "".
func (s *Session) grantedFolder(kind, path string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, place := range s.allowedNow(kind) {
		if inside(place, path) {
			return place
		}
	}
	return ""
}

// changeFolders lists every folder commands may change: the starting folder when free, temporary
// folders, and the folders the person allowed.
func (s *Session) changeFolders() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var folders []string
	if s.free {
		folders = append(folders, s.start)
	}
	folders = append(folders, s.temp...)
	return append(folders, s.allowedNow(NeedChange)...)
}

// networkAllowed reports whether commands may use the internet for the rest of the run.
func (s *Session) networkAllowed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.allowedNow(NeedNetwork)) > 0
}

// resolve turns a path from the model into an absolute path as shown and the real path it leads to,
// with links followed as far as the path exists.
func (s *Session) resolve(name string) (shown, real string) {
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		name = s.shown
	case name == "~" || strings.HasPrefix(name, "~/"):
		if home, err := os.UserHomeDir(); err == nil {
			name = filepath.Join(home, name[1:])
		}
	case !filepath.IsAbs(name):
		name = filepath.Join(s.shown, name)
	}
	shown = filepath.Clean(name)
	current, rest := shown, ""
	for {
		if r, err := filepath.EvalSymlinks(current); err == nil {
			return shown, filepath.Join(r, rest)
		}
		parent := filepath.Dir(current)
		if parent == current {
			return shown, shown
		}
		rest = filepath.Join(filepath.Base(current), rest)
		current = parent
	}
}

// tilde writes a path with the home folder as ~, so the person's account name is never sent to a model.
// It also matches the path's resolved form, e.g. on Windows a short name such as C:\Users\RUNNER~1.
func (s *Session) tilde(path string) string {
	home, _ := os.UserHomeDir()
	homes := []string{home, s.home}
	for _, h := range []string{home, s.home} {
		if h != "" {
			if r, err := filepath.EvalSymlinks(h); err == nil {
				homes = append(homes, r)
			}
		}
	}
	_, real := s.resolve(path)
	for _, p := range []string{path, real} {
		for _, h := range homes {
			if h == "" {
				continue
			}
			if p == h {
				return "~"
			}
			if rel, err := filepath.Rel(h, p); err == nil && filepath.IsLocal(rel) {
				return "~/" + filepath.ToSlash(rel)
			}
		}
	}
	return path
}

// secret reports whether a real path usually holds keys or passwords.
func (s *Session) secret(real string) bool {
	base := filepath.Base(real)
	if secretNames.MatchString(base) && !notSecret.MatchString(base) {
		return true
	}
	for _, part := range strings.Split(filepath.ToSlash(real), "/") {
		if slices.Contains(secretFolders, part) {
			return true
		}
	}
	if s.home != "" {
		for _, h := range secretHomes {
			if inside(filepath.Join(s.home, h), real) {
				return true
			}
		}
	}
	return false
}

// engineFile reports whether a real path is the engine's own: its folder, settings or keys.
func (s *Session) engineFile(real string) bool {
	if s.engine != "" && inside(s.engine, real) {
		return true
	}
	for _, part := range strings.Split(filepath.ToSlash(real), "/") {
		if part == ".nexalware" || part == "nexalware.toml" {
			return true
		}
	}
	return false
}

// inSystem reports whether a real path is in a system folder.
func (s *Session) inSystem(real string) bool {
	for _, f := range systemFolders() {
		if f != "" && inside(f, real) {
			return true
		}
	}
	return false
}

// narrow keeps agents of the run to what both the folders they may use so far and these real folders
// hold, so the strictest list always wins.
func (s *Session) narrow(folders []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.limited {
		s.limit, s.limited = slices.Clone(folders), true
		return
	}
	var both []string
	for _, a := range s.limit {
		for _, b := range folders {
			switch {
			case inside(b, a):
				both = append(both, a)
			case inside(a, b):
				both = append(both, b)
			}
		}
	}
	slices.Sort(both)
	s.limit = slices.Compact(both)
}

// canOnlyUse keeps the run to the folders a developer named for a tool, or to the home folder and the
// starting folder when they named none.
func (s *Session) canOnlyUse(names *[]string) error {
	folders := []string{s.start}
	if s.home != "" {
		folders = append(folders, s.home)
	}
	if names != nil {
		if len(*names) == 0 {
			return errors.New("can_only_use needs at least one folder, e.g. [\"~/projects\"]")
		}
		folders = folders[:0]
		for _, name := range *names {
			shown, real := s.resolve(name)
			if info, err := os.Stat(real); err != nil || !info.IsDir() {
				return fmt.Errorf("can_only_use: %s is not a folder on this computer", s.tilde(shown))
			}
			folders = append(folders, real)
		}
		if !slices.ContainsFunc(folders, func(f string) bool { return inside(f, s.start) }) {
			return fmt.Errorf("can_only_use: the program runs in %s, which is not inside any of these folders; add it", s.Start())
		}
	}
	s.narrow(folders)
	return nil
}

// usable returns the only folders agents of the run may use and whether there is such a limit.
func (s *Session) usable() ([]string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.limit), s.limited
}

// outside reports whether a real path is outside the folders agents of the run may use.
func (s *Session) outside(real string) bool {
	folders, limited := s.usable()
	if !limited || s.inTemp(real) {
		return false
	}
	return !slices.ContainsFunc(folders, func(f string) bool { return inside(f, real) })
}

// refuseOutside is the error for a path outside the folders agents of the run may use.
func (s *Session) refuseOutside(shown string) error {
	return fmt.Errorf("%s is outside the folders this agent can use, so it was not used. The program's "+
		"developer sets these with can_only_use, and the computer's owner with agents_can_only_use in "+
		"nexalware.toml; tell the person which folder you need", s.tilde(shown))
}

// everyChange is the weight of a command, which runs alone; a file change weighs one.
const everyChange = 1 << 30

// alone waits until no other command or file change of the run is under way and holds them off until
// the returned function is called.
func (s *Session) alone(ctx context.Context) (func(), error) {
	if err := s.changes.Acquire(ctx, everyChange); err != nil {
		return nil, errors.New("the run ended while this command waited for another agent's command to finish")
	}
	return func() { s.changes.Release(everyChange) }, nil
}

// lock holds the files at these real paths until the returned function is called, so no other agent
// of the run changes them meanwhile and no command runs. Files are locked in order, so two agents never
// wait on each other.
func (s *Session) lock(ctx context.Context, paths ...string) (func(), error) {
	if err := s.changes.Acquire(ctx, 1); err != nil {
		return nil, errors.New("the run ended while this change waited for another agent's command to finish")
	}
	sorted := slices.Clone(paths)
	slices.Sort(sorted)
	sorted = slices.Compact(sorted)
	held := make([]*sync.Mutex, 0, len(sorted))
	for _, p := range sorted {
		s.mu.Lock()
		l, ok := s.locks[p]
		if !ok {
			l = &sync.Mutex{}
			s.locks[p] = l
		}
		s.mu.Unlock()
		l.Lock()
		held = append(held, l)
	}
	return func() {
		for _, l := range held {
			l.Unlock()
		}
		s.changes.Release(1)
	}, nil
}

// inTemp reports whether a real path is in a temporary folder.
func (s *Session) inTemp(real string) bool {
	return slices.ContainsFunc(s.temp, func(t string) bool { return inside(t, real) })
}

// forReading checks a path the agent wants to read: it returns the real path and what must be allowed.
func (s *Session) forReading(name string) (string, string, []Need, error) {
	shown, real := s.resolve(name)
	if s.engineFile(real) {
		return "", "", nil, fmt.Errorf("%s belongs to the engine, so agents may not open it", s.tilde(shown))
	}
	if s.outside(real) && !s.inSystem(real) {
		return "", "", nil, s.refuseOutside(shown)
	}
	if s.secret(real) {
		return shown, real, []Need{{Kind: NeedSecret, Place: real, Words: "read " + s.tilde(shown) + ", which usually holds keys or passwords"}}, nil
	}
	return shown, real, nil, nil
}

// forChanging checks a path the agent wants to change or delete: it returns the real path, the folder
// that bounds the change, and what must be allowed.
func (s *Session) forChanging(name, kind string) (shown, real, bound string, needs []Need, err error) {
	shown, real = s.resolve(name)
	folder := filepath.Dir(real)
	verb := "change files in " + s.tilde(filepath.Dir(shown))
	if kind == NeedDelete {
		verb = "delete " + s.tilde(shown)
	}
	switch {
	case s.engineFile(real):
		return "", "", "", nil, fmt.Errorf("%s belongs to the engine, so agents may not change it", s.tilde(shown))
	case filepath.Dir(real) == real || real == s.home || real == s.start:
		return "", "", "", nil, errors.New("name a file or folder inside a folder, not a whole folder like this one")
	case s.outside(real):
		return "", "", "", nil, s.refuseOutside(shown)
	case s.secret(real):
		return shown, real, folder, []Need{{Kind: NeedSecret, Place: real, Words: verb + ", which usually holds keys or passwords"}}, nil
	case s.inSystem(real):
		return shown, real, folder, []Need{{Kind: NeedSystem, Place: folder, Words: verb + ", a system folder"}}, nil
	case kind == NeedChange && s.inTemp(real):
		return shown, real, folder, nil, nil
	case kind == NeedChange && s.free && inside(s.start, real):
		if s.webRead() {
			return shown, real, s.start, []Need{s.afterWeb(verb)}, nil
		}
		return shown, real, s.start, nil, nil
	}
	if granted := s.grantedFolder(kind, real); granted != "" {
		return shown, real, granted, []Need{{Kind: kind, Place: folder, Words: verb}}, nil
	}
	return shown, real, folder, []Need{{Kind: kind, Place: folder, Words: verb}}, nil
}

// allowed checks, as a call runs, that everything it needs was allowed for the run or approved for
// this call.
func (s *Session) allowed(ctx context.Context, needs []Need) error {
	if approved(ctx) {
		return nil
	}
	if missing := s.Missing(needs); len(missing) > 0 {
		return fmt.Errorf("this needs the person's approval first: %s", missing[0].Words)
	}
	return nil
}

// markWeb notes that an agent of the run read the web.
func (s *Session) markWeb() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.readWeb = true
	s.mu.Unlock()
}

// webRead reports whether an agent of the run read the web.
func (s *Session) webRead() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readWeb
}

// afterWeb is the need to change the starting folder once the web was read; a yes for the task
// covers every later change there.
func (s *Session) afterWeb(verb string) Need {
	return Need{Kind: NeedChange, Place: s.start, Words: verb + " (it has read the web, so changes here ask first)", AfterWeb: true}
}

// inside reports whether target is base or under it.
func inside(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}

// boxed is how this run keeps commands inside their folders.
func (s *Session) boxed() sandboxKind {
	return sandboxKind(s.box.Load())
}

// sandboxFound turns on a sandbox installed during the run, for this run and every later one.
func (s *Session) sandboxFound(kind sandboxKind) {
	s.box.Store(int32(kind))
	if s.module != nil {
		s.module.box.Store(int32(kind))
	}
}

// near writes a path for the person: from the starting folder when it is inside it, else with the
// home folder as ~.
func (s *Session) near(path string) string {
	if rel, err := filepath.Rel(s.shown, path); err == nil && rel != "." && filepath.IsLocal(rel) {
		return rel
	}
	return s.tilde(path)
}
