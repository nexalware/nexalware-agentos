package tools

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// privateFolder is a folder macOS keeps private until the person lets an app use it.
//
// Fields:
//
//	path: Where it is, under the home folder.
//	name: What people call it, e.g. "Desktop folder".
//	turnOn: The switch under Files and Folders that allows it.
type privateFolder struct {
	path   string
	name   string
	turnOn string
}

var (
	privateFolders = []privateFolder{
		{path: "Desktop", name: "Desktop folder", turnOn: "Desktop Folder"},
		{path: "Documents", name: "Documents folder", turnOn: "Documents Folder"},
		{path: "Downloads", name: "Downloads folder", turnOn: "Downloads Folder"},
		{path: filepath.Join("Library", "Mobile Documents"), name: "iCloud Drive", turnOn: "iCloud Drive"},
	}
	notPermitted = regexp.MustCompile(`(?i)operation not permitted`)
)

// privateError is a file the operating system kept from the agent, with what the person can do.
//
// Fields:
//
//	q: What macOS refused and where the person allows it.
type privateError struct {
	q osQuestion
}

// Error tells the model what macOS refused and what to tell the person.
func (e privateError) Error() string {
	return refusedNote(e.q)
}

// privateQuestion is the question macOS answers for a folder it keeps private, when real is in one.
func (s *Session) privateQuestion(real string) (osQuestion, bool) {
	if runtime.GOOS != "darwin" || s.home == "" {
		return osQuestion{}, false
	}
	for _, folder := range privateFolders {
		top := filepath.Join(s.home, folder.path)
		if real == top || strings.HasPrefix(real, top+string(filepath.Separator)) {
			host := hostApp()
			return osQuestion{
				key:    "files:" + folder.path,
				asking: "let " + host + " open your " + folder.name,
				settings: "System Settings → Privacy & Security → Files and Folders → " + host + ", then turn on " + folder.turnOn +
					" (if " + host + " is not in that list, turn it on under Full Disk Access instead)",
				refused: notPermitted,
				pane:    "Privacy_FilesAndFolders",
				check:   func() bool { return keptPrivate(top) },
			}, true
		}
	}
	return osQuestion{}, false
}

// privateIn lists the questions for the private folders a command names, written with ~, $HOME or
// in full.
func (s *Session) privateIn(command string) []osQuestion {
	if runtime.GOOS != "darwin" || s.home == "" {
		return nil
	}
	var found []osQuestion
	for _, folder := range privateFolders {
		rest := filepath.ToSlash(folder.path)
		for _, start := range []string{"~/", "$HOME/", "${HOME}/", filepath.ToSlash(s.home) + "/"} {
			if strings.Contains(command, start+rest) {
				if q, ok := s.privateQuestion(filepath.Join(s.home, folder.path)); ok {
					found = append(found, q)
				}
				break
			}
		}
	}
	return found
}

// keptPrivate reports whether the operating system itself refuses the engine a folder, so a refusal
// is never blamed on it when the agent's own sandbox said no.
var keptPrivate = osKeepsPrivate

// osKeepsPrivate reports whether reading a folder is refused by the operating system.
func osKeepsPrivate(folder string) bool {
	_, err := os.ReadDir(folder)
	return errors.Is(err, fs.ErrPermission)
}
