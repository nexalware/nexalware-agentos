// Package toolcounts learns which tools of a service most people use, without keeping who they are.
package toolcounts

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"sync"
	"time"
)

const (
	fewestUsers  = 5
	mostTop      = 5
	mostUsers    = 500
	mostLists    = 200
	queueSize    = 1024
	saveEvery    = time.Minute
	unusedFor    = 30 * 24 * time.Hour
	maxFileBytes = 64 << 20
	fileVersion  = 1
	userHashSize = 12
)

// Counts keeps the different users of each tool as keyed hashes and which tools most of them use.
//
// Fields:
//
//	path: The file; "" keeps counts in memory only.
//	mark: Identifies the key, so a file made with another key is not used.
//	top: The most-used tools per tool list, ready to read.
type Counts struct {
	path  string
	key   []byte
	mark  string
	log   func() *slog.Logger
	queue chan event
	quit  chan struct{}
	done  chan struct{}
	once  sync.Once

	lists  map[string]*list
	dirty  bool
	warned bool

	mu  sync.RWMutex
	top map[string][]string
}

// event is one use of a tool, or a request to save.
type event struct {
	list, tool, user string
	saved            chan struct{}
}

// list is one tool list's counts: hashed users by tool.
type list struct {
	seen  time.Time
	tools map[string]map[string]struct{}
}

// file is the counts as saved.
type file struct {
	Version int                 `json:"version"`
	Mark    string              `json:"key_mark"`
	Lists   map[string]fileList `json:"lists"`
}

// fileList is one tool list as saved.
type fileList struct {
	Seen  time.Time           `json:"seen"`
	Tools map[string][]string `json:"tools"`
}

// New starts counting with the counts in path; without a key, counts stay in memory and end with the engine.
func New(path string, key []byte, log func() *slog.Logger) *Counts {
	if len(key) == 0 {
		path, key = "", make([]byte, 32)
		_, _ = rand.Read(key)
	}
	c := &Counts{path: path, key: key, log: log, queue: make(chan event, queueSize), quit: make(chan struct{}),
		done: make(chan struct{}), lists: map[string]*list{}, top: map[string][]string{}}
	c.mark = c.hash("which key")
	if err := c.load(); err != nil {
		c.log().Warn("the most-used tools could not be read, so counting starts again", "for_developer", err.Error())
	}
	go c.work()
	return c
}

// Used counts that a user's call of a tool ran; it never waits, and drops the count when too many are waiting.
func (c *Counts) Used(listID, tool, user string) {
	if c == nil || listID == "" || user == "" {
		return
	}
	select {
	case c.queue <- event{list: listID, tool: tool, user: user}:
	default:
	}
}

// Top returns a tool list's most-used tools, most used first; only tools enough different users ran.
func (c *Counts) Top(listID string) []string {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.top[listID]
}

// Save writes what was counted so far and returns once it is written.
func (c *Counts) Save() {
	if c == nil {
		return
	}
	saved := make(chan struct{})
	select {
	case c.queue <- event{saved: saved}:
	case <-c.done:
		return
	}
	select {
	case <-saved:
	case <-c.done:
	}
}

// Close saves the counts and stops counting.
func (c *Counts) Close() {
	if c == nil {
		return
	}
	c.once.Do(func() { close(c.quit) })
	<-c.done
}

// work counts and saves in the background, so runs never wait for it.
func (c *Counts) work() {
	defer close(c.done)
	tick := time.NewTicker(saveEvery)
	defer tick.Stop()
	for {
		select {
		case e := <-c.queue:
			c.take(e)
		case <-tick.C:
			c.save()
		case <-c.quit:
			for {
				select {
				case e := <-c.queue:
					c.take(e)
				default:
					c.save()
					return
				}
			}
		}
	}
}

// take handles one event.
func (c *Counts) take(e event) {
	if e.saved != nil {
		c.save()
		close(e.saved)
		return
	}
	l, ok := c.lists[e.list]
	if !ok {
		l = &list{tools: map[string]map[string]struct{}{}}
		c.lists[e.list] = l
	}
	l.seen = time.Now()
	c.dirty = true
	users := l.tools[e.tool]
	if users == nil {
		users = map[string]struct{}{}
		l.tools[e.tool] = users
	}
	user := c.hash(e.list + "\x00" + e.user)
	if _, known := users[user]; !known && len(users) < mostUsers {
		users[user] = struct{}{}
		c.publish(e.list)
	}
	if len(c.lists) > mostLists {
		c.forgetOld()
	}
}

// publish works out a tool list's most-used tools again.
func (c *Counts) publish(id string) {
	l := c.lists[id]
	var names []string
	for name, users := range l.tools {
		if len(users) >= fewestUsers {
			names = append(names, name)
		}
	}
	sort.Slice(names, func(i, j int) bool {
		a, b := len(l.tools[names[i]]), len(l.tools[names[j]])
		if a != b {
			return a > b
		}
		return names[i] < names[j]
	})
	if len(names) > mostTop {
		names = names[:mostTop]
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(names) == 0 {
		delete(c.top, id)
		return
	}
	c.top[id] = names
}

// forgetOld drops tool lists nobody used for a while, and the oldest past the most that are kept.
func (c *Counts) forgetOld() {
	ids := slices.Collect(maps.Keys(c.lists))
	sort.Slice(ids, func(i, j int) bool { return c.lists[ids[i]].seen.After(c.lists[ids[j]].seen) })
	for i, id := range ids {
		if i < mostLists && time.Since(c.lists[id].seen) < unusedFor {
			continue
		}
		delete(c.lists, id)
		c.dirty = true
		c.mu.Lock()
		delete(c.top, id)
		c.mu.Unlock()
	}
}

// hash hides a value behind the key.
func (c *Counts) hash(value string) string {
	h := hmac.New(sha256.New, c.key)
	h.Write([]byte(value))
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil)[:userHashSize])
}

// load reads the saved counts; a missing file or one made with another key starts empty.
func (c *Counts) load() error {
	if c.path == "" {
		return nil
	}
	info, err := os.Stat(c.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > maxFileBytes {
		return fmt.Errorf("%s is not a counts file", c.path)
	}
	data, err := os.ReadFile(c.path)
	if err != nil {
		return err
	}
	var f file
	if err := json.Unmarshal(data, &f); err != nil {
		return fmt.Errorf("%s is damaged: %w", c.path, err)
	}
	if f.Version != fileVersion || f.Mark != c.mark {
		return nil
	}
	for id, saved := range f.Lists {
		l := &list{seen: saved.Seen, tools: map[string]map[string]struct{}{}}
		for name, users := range saved.Tools {
			l.tools[name] = map[string]struct{}{}
			for _, u := range users {
				l.tools[name][u] = struct{}{}
			}
		}
		c.lists[id] = l
		c.publish(id)
	}
	c.forgetOld()
	return nil
}

// save writes the counts when they changed; a failure is logged once and tried again later.
func (c *Counts) save() {
	if c.path == "" || !c.dirty {
		return
	}
	c.forgetOld()
	if err := c.write(); err != nil {
		if !c.warned {
			c.warned = true
			c.log().Warn("the most-used tools could not be saved; agents work as usual", "for_developer", err.Error())
		}
		return
	}
	c.dirty, c.warned = false, false
}

// write replaces the counts file, readable by its owner only.
func (c *Counts) write() error {
	f := file{Version: fileVersion, Mark: c.mark, Lists: map[string]fileList{}}
	for id, l := range c.lists {
		saved := fileList{Seen: l.seen, Tools: map[string][]string{}}
		for name, users := range l.tools {
			saved.Tools[name] = slices.Sorted(maps.Keys(users))
		}
		f.Lists[id] = saved
	}
	data, err := json.Marshal(f)
	if err != nil {
		return err
	}
	dir := filepath.Dir(c.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, filepath.Base(c.path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), c.path)
}
