package tools

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// alwaysFile holds the answers of "always", in the engine's own folder, where agents can never change it.
const alwaysFile = "approvals.json"

// Saved is one "always" answer: an agent may do one kind of thing in one place in every task, on this
// computer, until the person forgets it.
//
// Fields:
//
//	Agent: The name of the program's agent it was given to.
//	Kind: The Need kind: change, delete, network or command.
//	Place: The real folder, the program for commands, or "internet".
//	Words: What was allowed, in plain words, e.g. "change files in ~/Videos".
//	When: When the person said always.
type Saved struct {
	Agent string    `json:"agent"`
	Kind  string    `json:"kind"`
	Place string    `json:"place"`
	Words string    `json:"words"`
	When  time.Time `json:"when"`
}

// savedList is the file's shape, versioned so later engines can read older files.
type savedList struct {
	Version int     `json:"version"`
	Saved   []Saved `json:"saved"`
}

// CanSave reports whether every need may be allowed always; keys, system folders and installs are
// asked about every time, so they never are, nor what is asked because the web was read.
func CanSave(needs []Need) bool {
	if len(needs) == 0 {
		return false
	}
	for _, n := range needs {
		if n.AfterWeb || !slices.Contains([]string{NeedChange, NeedDelete, NeedNetwork, NeedCommand}, n.Kind) {
			return false
		}
	}
	return true
}

// LoadSaved reads the "always" answers kept in the engine folder dataDir; none when there is no file.
func LoadSaved(dataDir string) ([]Saved, error) {
	data, err := os.ReadFile(filepath.Join(dataDir, alwaysFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("the saved approvals could not be read: %w", err)
	}
	var list savedList
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("%s is damaged; fix or delete it to start again: %w", filepath.Join(dataDir, alwaysFile), err)
	}
	return list.Saved, nil
}

// WriteSaved replaces the "always" answers kept in the engine folder dataDir, readable by its owner only.
func WriteSaved(dataDir string, saved []Saved) error {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return fmt.Errorf("the engine folder could not be made: %w", err)
	}
	data, err := json.MarshalIndent(savedList{Version: 1, Saved: saved}, "", "  ")
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(dataDir, alwaysFile+".*")
	if err != nil {
		return fmt.Errorf("the saved approvals could not be written: %w", err)
	}
	defer os.Remove(temp.Name())
	if _, err := temp.Write(append(data, '\n')); err != nil {
		temp.Close()
		return fmt.Errorf("the saved approvals could not be written: %w", err)
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), filepath.Join(dataDir, alwaysFile))
}

// general is what a need allows when given always, in plain words for the list of saved approvals.
func (s *Session) general(n Need) string {
	switch n.Kind {
	case NeedChange:
		return "change files in " + s.tilde(n.Place)
	case NeedDelete:
		return "delete files in " + s.tilde(n.Place)
	case NeedNetwork:
		return "let commands use the internet"
	case NeedCommand:
		return "run " + n.Place + " commands"
	}
	return n.Words
}

// Always allows needs for this and every later task of the session's agent, and saves them.
func (s *Session) Always(needs []Need) error {
	if !CanSave(needs) {
		return errors.New("only changes, deletes, the internet and commands can be allowed always")
	}
	s.Grant(needs)
	if s.saved == nil || s.engine == "" {
		return errors.New("this run cannot save approvals")
	}
	s.saved.Lock()
	defer s.saved.Unlock()
	all, err := LoadSaved(s.engine)
	if err != nil {
		return err
	}
	for _, n := range needs {
		if slices.ContainsFunc(all, func(v Saved) bool { return v.Agent == s.agent && v.Kind == n.Kind && v.Place == n.Place }) {
			continue
		}
		all = append(all, Saved{Agent: s.agent, Kind: n.Kind, Place: n.Place, Words: s.general(n), When: time.Now().UTC()})
	}
	return WriteSaved(s.engine, all)
}
