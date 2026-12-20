package toolcounts

import (
	"bytes"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

var testKey = []byte("0123456789abcdef0123456789abcdef")

func counting(t *testing.T, path string, key []byte) (*Counts, *bytes.Buffer) {
	t.Helper()
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	c := New(path, key, func() *slog.Logger { return log })
	t.Cleanup(c.Close)
	return c, &logs
}

func usedBy(c *Counts, tool string, users int) {
	for i := range users {
		c.Used("list", tool, fmt.Sprintf("person-%d", i))
	}
}

func TestAToolIsPopularOnlyAfterFiveDifferentUsers(t *testing.T) {
	c, _ := counting(t, "", nil)
	usedBy(c, "logs", 4)
	for range 100 {
		c.Used("list", "delete", "person-1")
		c.Used("list", "logs", "person-1")
		c.Used("list", "logs", "")
	}
	c.Save()
	if top := c.Top("list"); len(top) != 0 {
		t.Fatalf("4 users and one busy user must not make a tool popular, got %v", top)
	}
	c.Used("list", "logs", "person-4")
	c.Save()
	if top := c.Top("list"); !slices.Equal(top, []string{"logs"}) {
		t.Fatalf("5 users must make it popular, got %v", top)
	}
	if top := c.Top("another list"); len(top) != 0 {
		t.Fatalf("another tool list got %v", top)
	}
}

func TestTheFiveMostUsedComeFirst(t *testing.T) {
	c, _ := counting(t, "", nil)
	for i := range 8 {
		usedBy(c, fmt.Sprintf("tool%d", i), 5+i)
	}
	c.Save()
	if top := c.Top("list"); !slices.Equal(top, []string{"tool7", "tool6", "tool5", "tool4", "tool3"}) {
		t.Fatalf("got %v", top)
	}
}

func TestCountsSurviveARestartWithoutNamingAnyone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "engine", "tool-counts.json")
	c, _ := counting(t, path, testKey)
	usedBy(c, "logs", 5)
	c.Close()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "person") {
		t.Fatalf("the file names its users: %s", data)
	}
	if info, _ := os.Stat(path); runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("others can read the file: %v", info.Mode())
	}
	again, _ := counting(t, path, testKey)
	if top := again.Top("list"); !slices.Equal(top, []string{"logs"}) {
		t.Fatalf("after a restart got %v", top)
	}
	other, _ := counting(t, path, []byte("another key another key another k"))
	if top := other.Top("list"); len(top) != 0 {
		t.Fatalf("counts made with another key must not be used, got %v", top)
	}
}

func TestABrokenFileStartsAgainWithOneWarning(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tool-counts.json")
	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, logs := counting(t, path, testKey)
	if strings.Count(logs.String(), "counting starts again") != 1 {
		t.Fatalf("logs = %s", logs)
	}
	usedBy(c, "logs", 5)
	c.Save()
	if top := c.Top("list"); !slices.Equal(top, []string{"logs"}) {
		t.Fatalf("got %v", top)
	}
}

func TestAFolderThatCannotBeWrittenChangesNothing(t *testing.T) {
	blocked := filepath.Join(t.TempDir(), "a file")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	c, logs := counting(t, filepath.Join(blocked, "tool-counts.json"), testKey)
	usedBy(c, "logs", 5)
	c.Save()
	c.Used("list", "logs", "someone else")
	c.Save()
	if top := c.Top("list"); !slices.Equal(top, []string{"logs"}) {
		t.Fatalf("got %v", top)
	}
	if strings.Count(logs.String(), "could not be saved") != 1 {
		t.Fatalf("want one warning: %s", logs)
	}
}

func TestToolListsNobodyUsesAreForgotten(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tool-counts.json")
	c, _ := counting(t, path, testKey)
	usedBy(c, "logs", 5)
	c.Close()
	c.lists["list"].seen = time.Now().Add(-unusedFor - time.Hour)
	if err := c.write(); err != nil {
		t.Fatal(err)
	}
	again, _ := counting(t, path, testKey)
	if top := again.Top("list"); len(top) != 0 {
		t.Fatalf("got %v", top)
	}
}

func TestCountingNeverSlowsARun(t *testing.T) {
	c, _ := counting(t, "", nil)
	began := time.Now()
	for i := range 10_000 {
		c.Used("list", "logs", fmt.Sprint(i))
		c.Top("list")
	}
	if each := time.Since(began) / 10_000; each > time.Millisecond {
		t.Fatalf("one count took %s", each)
	}
	var off *Counts
	off.Used("list", "logs", "ada")
	if off.Top("list") != nil {
		t.Fatal("turned off, nothing is popular")
	}
	off.Close()
}
