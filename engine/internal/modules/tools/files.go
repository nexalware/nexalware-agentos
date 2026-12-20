package tools

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	maxReadLines    = 5000
	defaultLines    = 2000
	maxOutputChars  = 100_000
	maxWriteBytes   = 4 << 20
	maxEditBytes    = 8 << 20
	maxSearchBytes  = 2 << 20
	maxListed       = 500
	maxDepth        = 4
	maxFound        = 200
	maxMatches      = 100
	maxVisited      = 50_000
	maxMatchChars   = 300
	maxManyFiles    = 20
	binaryProbeSize = 8 << 10
)

// skippedFolders are never walked by list_folder, find_files and search_text.
var skippedFolders = []string{".git", "node_modules", ".venv", "venv", "__pycache__", ".nexalware", ".ssh", ".aws", ".gnupg", ".kube", ".docker", ".tox", ".mypy_cache", ".pytest_cache", ".next", "dist", "build", "target"}

// filesTool is the file tools of one run.
type filesTool struct {
	s *Session
}

// pathParam is the JSON Schema of a path argument.
const pathParam = `{"type":"string","minLength":1,"maxLength":4096}`

// fileTools makes the file tools of a session: reading, finding and searching never ask, except for
// files that hold keys; changes outside the starting folder and every delete ask first.
func fileTools(s *Session) []Tool {
	f := &filesTool{s: s}
	where := "Paths may be absolute, start with ~, or be relative to the starting folder " + s.Start() + "."
	list := []Tool{
		{Name: "read_file", Touches: "files", Run: f.readFile, Needs: f.readNeeds("path"),
			Description: "Reads a text file, a range of lines at a time. " + where,
			Parameters: `{"type":"object","properties":{"path":` + pathParam + `,` +
				`"start_line":{"type":"integer","minimum":1,"description":"First line to read; 1 when left out."},` +
				`"max_lines":{"type":"integer","minimum":1,"maximum":5000,"description":"How many lines; 2000 when left out."}},` +
				`"required":["path"],"additionalProperties":false}`},
		{Name: "read_files", Touches: "files", Run: f.readFiles, Needs: f.readManyNeeds,
			Description: "Reads up to 20 text files at once, e.g. every file of a small package. " + where,
			Parameters: `{"type":"object","properties":{"paths":{"type":"array","minItems":1,"maxItems":20,"items":` + pathParam + `}},` +
				`"required":["paths"],"additionalProperties":false}`},
		{Name: "list_folder", Touches: "files", Run: f.listFolder, Needs: f.readNeeds("path"),
			Description: "Lists what is in a folder, with sizes, as a tree up to 4 levels deep. " + where,
			Parameters: `{"type":"object","properties":{"path":{"type":"string","maxLength":4096,"description":"The folder; the starting folder when left out."},` +
				`"depth":{"type":"integer","minimum":1,"maximum":4,"description":"How many levels; 1 when left out."}},"additionalProperties":false}`},
		{Name: "find_files", Touches: "files", Run: f.findFiles, Needs: f.readNeeds("path"),
			Description: "Finds files by name, e.g. *.md, or by path with ** for any folders, e.g. src/**/test_*.py. " + where,
			Parameters: `{"type":"object","properties":{"pattern":{"type":"string","minLength":1,"maxLength":512},` +
				`"path":{"type":"string","maxLength":4096,"description":"The folder to look in; the starting folder when left out."}},` +
				`"required":["pattern"],"additionalProperties":false}`},
		{Name: "search_text", Touches: "files", Run: f.searchText, Needs: f.readNeeds("path"),
			Description: "Finds lines that contain some text, or match a regular expression, in the text files under a folder. " + where,
			Parameters: `{"type":"object","properties":{"text":{"type":"string","minLength":1,"maxLength":512},` +
				`"path":{"type":"string","maxLength":4096,"description":"The folder or file to search; the starting folder when left out."},` +
				`"file_pattern":{"type":"string","maxLength":512,"description":"Only files whose names match, e.g. *.go."},` +
				`"regex":{"type":"boolean","description":"Treat text as a regular expression."},` +
				`"case_sensitive":{"type":"boolean"}},"required":["text"],"additionalProperties":false}`},
		{Name: "write_file", Touches: "files", Changes: true, Run: f.writeFile, Needs: f.changeNeeds("path"),
			Description: "Creates a text file or replaces all of its content, making its folders when needed. " + where,
			Parameters: `{"type":"object","properties":{"path":` + pathParam + `,` +
				`"content":{"type":"string","maxLength":4194304}},"required":["path","content"],"additionalProperties":false}`},
		{Name: "edit_file", Touches: "files", Changes: true, Run: f.editFile, Needs: f.changeNeeds("path"),
			Description: "Replaces an exact piece of text in a file. The old text must appear exactly once, unless replace_all is set. " + where,
			Parameters: `{"type":"object","properties":{"path":` + pathParam + `,` +
				`"old_text":{"type":"string","minLength":1,"maxLength":1048576},"new_text":{"type":"string","maxLength":1048576},` +
				`"replace_all":{"type":"boolean"}},"required":["path","old_text","new_text"],"additionalProperties":false}`},
		{Name: "edit_files", Touches: "files", Changes: true, Run: f.editFiles, Needs: f.editManyNeeds,
			Description: "Changes up to 20 files in one step, all or nothing: if any change cannot be made, no file is changed. " +
				"Each change either replaces old_text with new_text, or sets the whole content of a new or existing file. " + where,
			Parameters: `{"type":"object","properties":{"changes":{"type":"array","minItems":1,"maxItems":20,"items":{"type":"object","properties":{` +
				`"path":` + pathParam + `,"old_text":{"type":"string","minLength":1,"maxLength":1048576},` +
				`"new_text":{"type":"string","maxLength":1048576},"content":{"type":"string","maxLength":4194304}},` +
				`"required":["path"],"additionalProperties":false}}},"required":["changes"],"additionalProperties":false}`},
		{Name: "make_folder", Touches: "files", Changes: true, Run: f.makeFolder, Needs: f.changeNeeds("path"),
			Description: "Makes a folder, with any folders above it that are missing. " + where,
			Parameters:  `{"type":"object","properties":{"path":` + pathParam + `},"required":["path"],"additionalProperties":false}`},
		{Name: "copy", Touches: "files", Changes: true, Run: f.copy, Needs: f.copyNeeds,
			Description: "Copies a file or folder. An existing target is only replaced with replace set, and then it goes to the trash first. " + where,
			Parameters: `{"type":"object","properties":{"from":` + pathParam + `,"to":` + pathParam + `,"replace":{"type":"boolean"}},` +
				`"required":["from","to"],"additionalProperties":false}`},
		{Name: "move", Touches: "files", Changes: true, Run: f.move, Needs: f.moveNeeds,
			Description: "Moves or renames a file or folder. An existing target is only replaced with replace set, and then it goes to the trash first. " + where,
			Parameters: `{"type":"object","properties":{"from":` + pathParam + `,"to":` + pathParam + `,"replace":{"type":"boolean"}},` +
				`"required":["from","to"],"additionalProperties":false}`},
		{Name: "delete", Touches: "files", Changes: true, Run: f.delete, Needs: f.deleteNeeds,
			Description: "Deletes a file or folder by moving it to the trash, from where the person can restore it. Always asks the person first. " + where,
			Parameters:  `{"type":"object","properties":{"path":` + pathParam + `},"required":["path"],"additionalProperties":false}`},
	}
	for i := range list {
		list[i].Run = f.helpWithPrivate(list[i].Run)
	}
	return list
}

// helpWithPrivate wraps a file tool so that, when macOS keeps a folder private, the person is told
// once how to allow it and System Settings is opened for them.
func (f *filesTool) helpWithPrivate(run func(context.Context, json.RawMessage) (string, error)) func(context.Context, json.RawMessage) (string, error) {
	return func(ctx context.Context, arguments json.RawMessage) (string, error) {
		out, err := run(ctx, arguments)
		var private privateError
		if errors.As(err, &private) {
			f.s.refuse(ctx, private.q)
		}
		return out, err
	}
}

// arg reads one string argument.
func arg(arguments json.RawMessage, name string) string {
	var values map[string]json.RawMessage
	_ = json.Unmarshal(arguments, &values)
	var v string
	_ = json.Unmarshal(values[name], &v)
	return v
}

// readNeeds is what reading the path in argument name needs.
func (f *filesTool) readNeeds(name string) func(json.RawMessage) ([]Need, error) {
	return func(arguments json.RawMessage) ([]Need, error) {
		_, _, needs, err := f.s.forReading(arg(arguments, name))
		return needs, err
	}
}

// changeNeeds is what changing the path in argument name needs.
func (f *filesTool) changeNeeds(name string) func(json.RawMessage) ([]Need, error) {
	return func(arguments json.RawMessage) ([]Need, error) {
		_, _, _, needs, err := f.s.forChanging(arg(arguments, name), NeedChange)
		return needs, err
	}
}

// readManyNeeds is what read_files needs.
func (f *filesTool) readManyNeeds(arguments json.RawMessage) ([]Need, error) {
	var in struct {
		Paths []string `json:"paths"`
	}
	_ = json.Unmarshal(arguments, &in)
	var all []Need
	for _, p := range in.Paths {
		_, _, needs, err := f.s.forReading(p)
		if err != nil {
			return nil, err
		}
		all = append(all, needs...)
	}
	return all, nil
}

// editManyNeeds is what edit_files needs.
func (f *filesTool) editManyNeeds(arguments json.RawMessage) ([]Need, error) {
	var in struct {
		Changes []struct {
			Path string `json:"path"`
		} `json:"changes"`
	}
	_ = json.Unmarshal(arguments, &in)
	var all []Need
	for _, c := range in.Changes {
		_, _, _, needs, err := f.s.forChanging(c.Path, NeedChange)
		if err != nil {
			return nil, err
		}
		all = append(all, needs...)
	}
	return all, nil
}

// copyNeeds is what copy needs: reading the source and changing the target's folder.
func (f *filesTool) copyNeeds(arguments json.RawMessage) ([]Need, error) {
	_, _, from, err := f.s.forReading(arg(arguments, "from"))
	if err != nil {
		return nil, err
	}
	_, _, _, to, err := f.s.forChanging(arg(arguments, "to"), NeedChange)
	return append(from, to...), err
}

// moveNeeds is what move needs: changing both folders.
func (f *filesTool) moveNeeds(arguments json.RawMessage) ([]Need, error) {
	_, _, _, from, err := f.s.forChanging(arg(arguments, "from"), NeedChange)
	if err != nil {
		return nil, err
	}
	_, _, _, to, err := f.s.forChanging(arg(arguments, "to"), NeedChange)
	return append(from, to...), err
}

// deleteNeeds is what delete needs.
func (f *filesTool) deleteNeeds(arguments json.RawMessage) ([]Need, error) {
	_, _, _, needs, err := f.s.forChanging(arg(arguments, "path"), NeedDelete)
	return needs, err
}

// readable checks a path for reading as the call runs, and returns it as shown and real.
func (f *filesTool) readable(ctx context.Context, name string) (string, string, error) {
	shown, real, needs, err := f.s.forReading(name)
	if err != nil {
		return "", "", err
	}
	if err := f.s.allowed(ctx, needs); err != nil {
		return "", "", err
	}
	return shown, real, nil
}

// target is a path that may be changed, opened inside the folder that bounds the change, so no link
// can lead the change anywhere else.
type target struct {
	shown, real string
	root        *os.Root
	rel         string
}

// changeable checks a path for changing as the call runs and opens its bounding folder.
func (f *filesTool) changeable(ctx context.Context, name, kind string) (*target, error) {
	shown, real, bound, needs, err := f.s.forChanging(name, kind)
	if err != nil {
		return nil, err
	}
	if err := f.s.allowed(ctx, needs); err != nil {
		return nil, err
	}
	for {
		if info, err := os.Stat(bound); err == nil && info.IsDir() {
			break
		}
		parent := filepath.Dir(bound)
		if parent == bound {
			return nil, fmt.Errorf("%s cannot be changed", f.s.tilde(shown))
		}
		bound = parent
	}
	root, err := os.OpenRoot(bound)
	if err != nil {
		return nil, fmt.Errorf("the folder %s cannot be opened", f.s.tilde(bound))
	}
	rel, err := filepath.Rel(bound, real)
	if err != nil || !filepath.IsLocal(rel) {
		root.Close()
		return nil, fmt.Errorf("%s cannot be changed", f.s.tilde(shown))
	}
	return &target{shown: shown, real: real, root: root, rel: rel}, nil
}

// readFile returns lines of a text file.
func (f *filesTool) readFile(ctx context.Context, arguments json.RawMessage) (string, error) {
	var in struct {
		Path      string `json:"path"`
		StartLine int    `json:"start_line"`
		MaxLines  int    `json:"max_lines"`
	}
	_ = json.Unmarshal(arguments, &in)
	out, err := f.lines(ctx, in.Path, in.StartLine, in.MaxLines, maxOutputChars)
	if err != nil {
		return "", err
	}
	return result(out)
}

// lines reads lines of a text file, at most limit characters.
func (f *filesTool) lines(ctx context.Context, name string, start, count, limit int) (map[string]any, error) {
	shown, real, err := f.readable(ctx, name)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(real)
	if err != nil {
		return nil, f.plain(shown, err)
	}
	defer file.Close()
	if info, err := file.Stat(); err == nil && info.IsDir() {
		return nil, fmt.Errorf("%s is a folder; use list_folder", f.s.tilde(shown))
	}
	reader := bufio.NewReader(file)
	if head, _ := reader.Peek(binaryProbeSize); bytes.IndexByte(head, 0) >= 0 || !utf8.Valid(trimPartialRune(head)) {
		return nil, fmt.Errorf("%s is not a text file", f.s.tilde(shown))
	}
	start = max(start, 1)
	if count <= 0 {
		count = defaultLines
	}
	count = min(count, maxReadLines)
	var text strings.Builder
	line, last, more := 0, 0, false
	for {
		content, err := reader.ReadString('\n')
		if content == "" && err != nil {
			break
		}
		line++
		if line < start {
			continue
		}
		if line >= start+count || text.Len()+len(content) > limit {
			more = true
			break
		}
		text.WriteString(content)
		last = line
		if err != nil {
			break
		}
	}
	if line < start && start > 1 {
		return nil, fmt.Errorf("%s has only %d lines", f.s.tilde(shown), line)
	}
	out := map[string]any{"path": f.s.tilde(shown), "start_line": start, "end_line": last, "text": text.String()}
	if more {
		out["more"] = fmt.Sprintf("the file goes on; read from start_line %d", last+1)
	}
	return out, nil
}

// readFiles reads several files, sharing the output limit between them.
func (f *filesTool) readFiles(ctx context.Context, arguments json.RawMessage) (string, error) {
	var in struct {
		Paths []string `json:"paths"`
	}
	_ = json.Unmarshal(arguments, &in)
	share := maxOutputChars / max(len(in.Paths), 1)
	files := make([]map[string]any, 0, len(in.Paths))
	for _, p := range in.Paths {
		out, err := f.lines(ctx, p, 1, maxReadLines, share)
		if err != nil {
			out = map[string]any{"path": p, "error": err.Error()}
		}
		files = append(files, out)
	}
	return result(map[string]any{"files": files})
}

// listFolder lists a folder as a tree, folders first.
func (f *filesTool) listFolder(ctx context.Context, arguments json.RawMessage) (string, error) {
	var in struct {
		Path  string `json:"path"`
		Depth int    `json:"depth"`
	}
	_ = json.Unmarshal(arguments, &in)
	shown, real, err := f.readable(ctx, in.Path)
	if err != nil {
		return "", err
	}
	depth := min(max(in.Depth, 1), maxDepth)
	type entry struct {
		Path string `json:"path"`
		Kind string `json:"kind"`
		Size int64  `json:"size,omitempty"`
	}
	var list []entry
	more := false
	var visit func(dir, prefix string, level int) error
	visit = func(dir, prefix string, level int) error {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		sort.SliceStable(entries, func(i, j int) bool {
			if entries[i].IsDir() != entries[j].IsDir() {
				return entries[i].IsDir()
			}
			return entries[i].Name() < entries[j].Name()
		})
		for _, e := range entries {
			if len(list) >= maxListed {
				more = true
				return nil
			}
			item := entry{Path: path.Join(prefix, e.Name()), Kind: "file"}
			switch {
			case e.IsDir():
				item.Kind = "folder"
			case e.Type()&fs.ModeSymlink != 0:
				item.Kind = "link"
			default:
				if info, err := e.Info(); err == nil {
					item.Size = info.Size()
				}
			}
			list = append(list, item)
			if e.IsDir() && level < depth && !slices.Contains(skippedFolders, e.Name()) {
				_ = visit(filepath.Join(dir, e.Name()), item.Path, level+1)
			}
		}
		return nil
	}
	if err := visit(real, "", 1); err != nil {
		if info, statErr := os.Stat(real); statErr == nil && !info.IsDir() {
			return "", fmt.Errorf("%s is a file; use read_file", f.s.tilde(shown))
		}
		return "", f.plain(shown, err)
	}
	out := map[string]any{"path": f.s.tilde(shown), "entries": list}
	if more {
		out["more"] = fmt.Sprintf("only the first %d entries are listed; use find_files or a smaller depth", maxListed)
	}
	return result(out)
}

// findFiles finds files whose name or path matches a pattern.
func (f *filesTool) findFiles(ctx context.Context, arguments json.RawMessage) (string, error) {
	var in struct {
		Pattern string `json:"pattern"`
		Path    string `json:"path"`
	}
	_ = json.Unmarshal(arguments, &in)
	match, err := globMatcher(in.Pattern)
	if err != nil {
		return "", err
	}
	shown, real, err := f.readable(ctx, in.Path)
	if err != nil {
		return "", err
	}
	var found []string
	more, err := f.walk(ctx, shown, real, func(shownFile, _ string, rel string) bool {
		if match(rel) {
			found = append(found, f.s.tilde(shownFile))
		}
		return len(found) < maxFound
	})
	if err != nil {
		return "", err
	}
	out := map[string]any{"files": found}
	if more {
		out["more"] = "the search stopped early; use a narrower pattern or folder"
	}
	return result(out)
}

// searchText finds lines that contain some text or match a regular expression.
func (f *filesTool) searchText(ctx context.Context, arguments json.RawMessage) (string, error) {
	var in struct {
		Text          string `json:"text"`
		Path          string `json:"path"`
		FilePattern   string `json:"file_pattern"`
		Regex         bool   `json:"regex"`
		CaseSensitive bool   `json:"case_sensitive"`
	}
	_ = json.Unmarshal(arguments, &in)
	expression := regexp.QuoteMeta(in.Text)
	if in.Regex {
		expression = in.Text
	}
	if !in.CaseSensitive {
		expression = "(?i)" + expression
	}
	pattern, err := regexp.Compile(expression)
	if err != nil {
		return "", fmt.Errorf("the regular expression is not valid: %v", err)
	}
	nameMatch := func(string) bool { return true }
	if in.FilePattern != "" {
		if nameMatch, err = globMatcher(in.FilePattern); err != nil {
			return "", err
		}
	}
	shown, real, err := f.readable(ctx, in.Path)
	if err != nil {
		return "", err
	}
	type match struct {
		Path string `json:"path"`
		Line int    `json:"line"`
		Text string `json:"text"`
	}
	var matches []match
	more, err := f.walk(ctx, shown, real, func(shownFile, realFile, rel string) bool {
		if !nameMatch(rel) {
			return true
		}
		info, err := os.Stat(realFile)
		if err != nil || info.Size() > maxSearchBytes {
			return true
		}
		content, err := os.ReadFile(realFile)
		if err != nil || bytes.IndexByte(content[:min(len(content), binaryProbeSize)], 0) >= 0 {
			return true
		}
		for i, line := range strings.Split(string(content), "\n") {
			if pattern.MatchString(line) {
				matches = append(matches, match{Path: f.s.tilde(shownFile), Line: i + 1, Text: clip(strings.TrimSpace(line), maxMatchChars)})
				if len(matches) >= maxMatches {
					return false
				}
			}
		}
		return true
	})
	if err != nil {
		return "", err
	}
	out := map[string]any{"matches": matches}
	if more {
		out["more"] = fmt.Sprintf("the search stopped at %d matches or %d files; narrow it down", maxMatches, maxVisited)
	}
	return result(out)
}

// walk visits the files under a folder, or one file, skipping folders of tools and keys, files that
// hold keys and the engine's own files, until visit returns false, a limit is reached or ctx ends; it
// reports whether it stopped early.
func (f *filesTool) walk(ctx context.Context, shown, real string, visit func(shownFile, realFile, rel string) bool) (bool, error) {
	if info, err := os.Stat(real); err == nil && !info.IsDir() {
		visit(shown, real, filepath.Base(real))
		return false, nil
	}
	visited, stopped := 0, false
	err := filepath.WalkDir(real, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			if name == real {
				return err
			}
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() {
			if name != real && (slices.Contains(skippedFolders, d.Name()) || f.s.engineFile(name) || f.s.secret(name)) {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || f.s.secret(name) || f.s.engineFile(name) {
			return nil
		}
		visited++
		rel, _ := filepath.Rel(real, name)
		if visited > maxVisited || !visit(filepath.Join(shown, rel), name, filepath.ToSlash(rel)) {
			stopped = true
			return fs.SkipAll
		}
		return nil
	})
	if err != nil {
		if ctx.Err() != nil {
			return false, errors.New("the run ended before the search finished")
		}
		return false, f.plain(shown, err)
	}
	return stopped, nil
}

// writeFile creates or replaces a file.
func (f *filesTool) writeFile(ctx context.Context, arguments json.RawMessage) (string, error) {
	var in struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	_ = json.Unmarshal(arguments, &in)
	if len(in.Content) > maxWriteBytes {
		return "", fmt.Errorf("the content is over %d bytes", maxWriteBytes)
	}
	t, err := f.changeable(ctx, in.Path, NeedChange)
	if err != nil {
		return "", err
	}
	defer t.root.Close()
	unlock, err := f.s.lock(ctx, t.real)
	if err != nil {
		return "", err
	}
	defer unlock()
	_, statErr := t.root.Stat(t.rel)
	before, _ := f.current(t)
	if err := f.put(t, []byte(in.Content)); err != nil {
		return "", err
	}
	showEdit(ctx, f.s.near(t.shown), before, in.Content, errors.Is(statErr, fs.ErrNotExist))
	return result(map[string]any{"path": f.s.tilde(t.shown), "bytes": len(in.Content), "created": errors.Is(statErr, fs.ErrNotExist)})
}

// put writes content to a target, making its folders: the content goes to a temporary file beside
// it that is then renamed over it, so the file is never left half written.
func (f *filesTool) put(t *target, content []byte) error {
	if dir := filepath.Dir(t.rel); dir != "." {
		if err := t.root.MkdirAll(dir, 0o755); err != nil {
			return f.plain(t.shown, err)
		}
	}
	mode := os.FileMode(0o644)
	if info, err := t.root.Stat(t.rel); err == nil {
		if info.IsDir() {
			return fmt.Errorf("%s is a folder", f.s.tilde(t.shown))
		}
		mode = info.Mode().Perm()
	}
	suffix := make([]byte, 6)
	_, _ = rand.Read(suffix)
	tmp := filepath.Join(filepath.Dir(t.rel), ".nexalware-"+hex.EncodeToString(suffix)+".tmp")
	file, err := t.root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return f.plain(t.shown, err)
	}
	_, err = file.Write(content)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = t.root.Rename(tmp, t.rel)
	}
	if err != nil {
		_ = t.root.Remove(tmp)
		return f.plain(t.shown, err)
	}
	return nil
}

// editFile replaces exact text in a file.
func (f *filesTool) editFile(ctx context.Context, arguments json.RawMessage) (string, error) {
	var in struct {
		Path       string `json:"path"`
		OldText    string `json:"old_text"`
		NewText    string `json:"new_text"`
		ReplaceAll bool   `json:"replace_all"`
	}
	_ = json.Unmarshal(arguments, &in)
	t, err := f.changeable(ctx, in.Path, NeedChange)
	if err != nil {
		return "", err
	}
	defer t.root.Close()
	unlock, err := f.s.lock(ctx, t.real)
	if err != nil {
		return "", err
	}
	defer unlock()
	content, err := f.current(t)
	if err != nil {
		return "", err
	}
	updated, n, err := f.replaced(t, content, in.OldText, in.NewText, in.ReplaceAll)
	if err != nil {
		return "", err
	}
	if err := f.put(t, []byte(updated)); err != nil {
		return "", err
	}
	showEdit(ctx, f.s.near(t.shown), content, updated, false)
	return result(map[string]any{"path": f.s.tilde(t.shown), "replaced": n})
}

// current reads a target's text for editing.
func (f *filesTool) current(t *target) (string, error) {
	info, err := t.root.Stat(t.rel)
	if err != nil {
		return "", f.plain(t.shown, err)
	}
	if info.IsDir() || info.Size() > maxEditBytes {
		return "", fmt.Errorf("%s is not a text file of at most %d bytes", f.s.tilde(t.shown), maxEditBytes)
	}
	content, err := t.root.ReadFile(t.rel)
	if err != nil {
		return "", f.plain(t.shown, err)
	}
	return string(content), nil
}

// replaced replaces old with new in content: once, where old must appear once, or everywhere.
func (f *filesTool) replaced(t *target, content, old, new string, all bool) (string, int, error) {
	n := strings.Count(content, old)
	switch {
	case n == 0:
		return "", 0, fmt.Errorf("old_text is not in %s; read the file again and copy the text exactly", f.s.tilde(t.shown))
	case n > 1 && !all:
		return "", 0, fmt.Errorf("old_text appears %d times in %s; include more of the text around it, or set replace_all", n, f.s.tilde(t.shown))
	}
	limit := 1
	if all {
		limit = -1
	}
	updated := strings.Replace(content, old, new, limit)
	if len(updated) > maxEditBytes {
		return "", 0, fmt.Errorf("%s would be over %d bytes", f.s.tilde(t.shown), maxEditBytes)
	}
	if !all {
		n = 1
	}
	return updated, n, nil
}

// editFiles makes every change or none: each is checked and prepared first, then written, and if a
// write fails the files already written are put back.
func (f *filesTool) editFiles(ctx context.Context, arguments json.RawMessage) (string, error) {
	var in struct {
		Changes []struct {
			Path    string  `json:"path"`
			OldText *string `json:"old_text"`
			NewText *string `json:"new_text"`
			Content *string `json:"content"`
		} `json:"changes"`
	}
	_ = json.Unmarshal(arguments, &in)
	type prepared struct {
		t       *target
		content []byte
		before  []byte
		existed bool
	}
	var ready []prepared
	defer func() {
		for _, p := range ready {
			p.t.root.Close()
		}
	}()
	seen := map[string]bool{}
	reals := make([]string, 0, len(in.Changes))
	for i, c := range in.Changes {
		t, err := f.changeable(ctx, c.Path, NeedChange)
		if err != nil {
			return "", fmt.Errorf("change %d: %w. No file was changed", i+1, err)
		}
		ready = append(ready, prepared{t: t})
		if seen[t.real] {
			return "", fmt.Errorf("change %d: %s is changed twice; put both changes in one. No file was changed", i+1, f.s.tilde(t.shown))
		}
		seen[t.real] = true
		reals = append(reals, t.real)
	}
	unlock, err := f.s.lock(ctx, reals...)
	if err != nil {
		return "", err
	}
	defer unlock()
	for i, c := range in.Changes {
		p := &ready[i]
		t := p.t
		before, readErr := t.root.ReadFile(t.rel)
		p.existed, p.before = readErr == nil, before
		switch {
		case c.Content != nil && c.OldText == nil && c.NewText == nil:
			p.content = []byte(*c.Content)
		case c.Content == nil && c.OldText != nil && c.NewText != nil:
			current, err := f.current(t)
			if err != nil {
				return "", fmt.Errorf("change %d: %w. No file was changed", i+1, err)
			}
			updated, _, err := f.replaced(t, current, *c.OldText, *c.NewText, false)
			if err != nil {
				return "", fmt.Errorf("change %d: %w. No file was changed", i+1, err)
			}
			p.content = []byte(updated)
		default:
			return "", fmt.Errorf("change %d: give either content, or old_text and new_text. No file was changed", i+1)
		}
	}
	for i, p := range ready {
		if err := f.put(p.t, p.content); err != nil {
			for _, done := range ready[:i] {
				if done.existed {
					_ = f.put(done.t, done.before)
				} else {
					_ = done.t.root.Remove(done.t.rel)
				}
			}
			return "", fmt.Errorf("%w; the files changed before it were put back", err)
		}
	}
	paths := make([]string, len(ready))
	for i, p := range ready {
		paths[i] = f.s.tilde(p.t.shown)
		showEdit(ctx, f.s.near(p.t.shown), string(p.before), string(p.content), !p.existed)
	}
	return result(map[string]any{"changed": paths})
}

// makeFolder makes a folder and any missing folders above it.
func (f *filesTool) makeFolder(ctx context.Context, arguments json.RawMessage) (string, error) {
	t, err := f.changeable(ctx, arg(arguments, "path"), NeedChange)
	if err != nil {
		return "", err
	}
	defer t.root.Close()
	unlock, err := f.s.lock(ctx, t.real)
	if err != nil {
		return "", err
	}
	defer unlock()
	if err := t.root.MkdirAll(t.rel, 0o755); err != nil {
		return "", f.plain(t.shown, err)
	}
	showChange(ctx, Change{Action: "made", Path: f.s.near(t.shown)})
	return result(map[string]any{"path": f.s.tilde(t.shown), "made": true})
}

// copy copies a file or folder.
func (f *filesTool) copy(ctx context.Context, arguments json.RawMessage) (string, error) {
	var in struct {
		From, To string
		Replace  bool
	}
	_ = json.Unmarshal(arguments, &in)
	fromShown, fromReal, err := f.readable(ctx, in.From)
	if err != nil {
		return "", err
	}
	to, err := f.changeable(ctx, in.To, NeedChange)
	if err != nil {
		return "", err
	}
	defer to.root.Close()
	unlock, err := f.s.lock(ctx, to.real)
	if err != nil {
		return "", err
	}
	defer unlock()
	if inside(fromReal, to.real) {
		return "", errors.New("a folder cannot be copied into itself")
	}
	if err := f.clear(to, in.Replace); err != nil {
		return "", err
	}
	if err := copyInto(to.root, to.rel, fromReal); err != nil {
		return "", f.plain(fromShown, err)
	}
	showChange(ctx, Change{Action: "copied", Path: f.s.near(fromShown) + " → " + f.s.near(to.shown)})
	return result(map[string]any{"from": f.s.tilde(fromShown), "to": f.s.tilde(to.shown)})
}

// move moves or renames a file or folder.
func (f *filesTool) move(ctx context.Context, arguments json.RawMessage) (string, error) {
	var in struct {
		From, To string
		Replace  bool
	}
	_ = json.Unmarshal(arguments, &in)
	from, err := f.changeable(ctx, in.From, NeedChange)
	if err != nil {
		return "", err
	}
	defer from.root.Close()
	to, err := f.changeable(ctx, in.To, NeedChange)
	if err != nil {
		return "", err
	}
	defer to.root.Close()
	unlock, err := f.s.lock(ctx, from.real, to.real)
	if err != nil {
		return "", err
	}
	defer unlock()
	if _, err := from.root.Lstat(from.rel); err != nil {
		return "", f.plain(from.shown, err)
	}
	if inside(from.real, to.real) {
		return "", errors.New("a folder cannot be moved into itself")
	}
	if err := f.clear(to, in.Replace); err != nil {
		return "", err
	}
	if dir := filepath.Dir(to.rel); dir != "." {
		if err := to.root.MkdirAll(dir, 0o755); err != nil {
			return "", f.plain(to.shown, err)
		}
	}
	if err := os.Rename(from.real, to.real); err != nil {
		if err := copyInto(to.root, to.rel, from.real); err != nil {
			return "", f.plain(from.shown, err)
		}
		if err := from.root.RemoveAll(from.rel); err != nil {
			return "", fmt.Errorf("%s was copied to %s but could not be removed from where it was", f.s.tilde(from.shown), f.s.tilde(to.shown))
		}
	}
	showChange(ctx, Change{Action: "moved", Path: f.s.near(from.shown) + " → " + f.s.near(to.shown)})
	return result(map[string]any{"from": f.s.tilde(from.shown), "to": f.s.tilde(to.shown)})
}

// clear makes way for a copy or move: an existing target goes to the trash only when replace is set.
func (f *filesTool) clear(t *target, replace bool) error {
	if _, err := t.root.Lstat(t.rel); err != nil {
		return nil
	}
	if !replace {
		return fmt.Errorf("%s already exists; set replace to replace it", f.s.tilde(t.shown))
	}
	_, err := f.toTrash(t)
	return err
}

// delete moves a file or folder to the trash.
func (f *filesTool) delete(ctx context.Context, arguments json.RawMessage) (string, error) {
	t, err := f.changeable(ctx, arg(arguments, "path"), NeedDelete)
	if err != nil {
		return "", err
	}
	defer t.root.Close()
	unlock, err := f.s.lock(ctx, t.real)
	if err != nil {
		return "", err
	}
	defer unlock()
	if _, err := t.root.Lstat(t.rel); err != nil {
		return "", f.plain(t.shown, err)
	}
	where, err := f.toTrash(t)
	if err != nil {
		return "", err
	}
	showChange(ctx, Change{Action: "deleted", Path: f.s.near(t.shown)})
	return result(map[string]any{"deleted": f.s.tilde(t.shown), "trash": f.s.tilde(where),
		"note": "It is in the trash and can be restored from there."})
}

// toTrash moves a target into this run's trash folder, keeping its path, and returns where it went.
func (f *filesTool) toTrash(t *target) (string, error) {
	where := filepath.Join(f.s.trash, strings.TrimPrefix(filepath.ToSlash(t.real), filepath.VolumeName(t.real)))
	if err := os.MkdirAll(filepath.Dir(where), 0o700); err != nil {
		return "", errors.New("the trash folder cannot be made, so nothing was deleted")
	}
	if err := os.Rename(t.real, where); err == nil {
		return where, nil
	}
	trash, err := os.OpenRoot(filepath.Dir(where))
	if err != nil {
		return "", errors.New("the trash folder cannot be opened, so nothing was deleted")
	}
	defer trash.Close()
	if err := copyInto(trash, filepath.Base(where), t.real); err != nil {
		return "", fmt.Errorf("%s could not be copied to the trash, so it was not deleted", f.s.tilde(t.shown))
	}
	if err := t.root.RemoveAll(t.rel); err != nil {
		return "", f.plain(t.shown, err)
	}
	return where, nil
}

// copyInto copies a file or folder at from to rel inside root; links are copied as links.
func copyInto(root *os.Root, rel, from string) error {
	info, err := os.Lstat(from)
	if err != nil {
		return err
	}
	switch {
	case info.Mode()&fs.ModeSymlink != 0:
		link, err := os.Readlink(from)
		if err != nil {
			return err
		}
		return root.Symlink(link, rel)
	case info.IsDir():
		if err := root.MkdirAll(rel, info.Mode().Perm()|0o700); err != nil {
			return err
		}
		entries, err := os.ReadDir(from)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := copyInto(root, filepath.Join(rel, e.Name()), filepath.Join(from, e.Name())); err != nil {
				return err
			}
		}
		return nil
	case !info.Mode().IsRegular():
		return nil
	}
	if dir := filepath.Dir(rel); dir != "." {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	src, err := os.Open(from)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := root.OpenFile(rel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm())
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	if closeErr := dst.Close(); err == nil {
		err = closeErr
	}
	return err
}

// plain says what went wrong with a file in plain words.
func (f *filesTool) plain(shown string, err error) error {
	name := f.s.tilde(shown)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("%s does not exist", name)
	case errors.Is(err, fs.ErrPermission):
		if q, ok := f.s.privateQuestion(filepath.Clean(shown)); ok && q.check() {
			return privateError{q: q}
		}
		return fmt.Errorf("this computer does not allow access to %s", name)
	case errors.Is(err, fs.ErrExist):
		return fmt.Errorf("%s already exists", name)
	case strings.Contains(err.Error(), "escapes") || strings.Contains(err.Error(), "outside"):
		return fmt.Errorf("%s leads somewhere else through a link, so it was not changed", name)
	}
	return fmt.Errorf("%s could not be used", name)
}

// globMatcher matches a slash path against a pattern: by name when the pattern has no slash, by
// path otherwise, where ** stands for any folders.
func globMatcher(pattern string) (func(string) bool, error) {
	pattern = filepath.ToSlash(strings.TrimSpace(pattern))
	if !strings.Contains(pattern, "/") {
		if _, err := path.Match(pattern, ""); err != nil {
			return nil, fmt.Errorf("the pattern %q is not valid", pattern)
		}
		return func(rel string) bool {
			ok, _ := path.Match(pattern, path.Base(rel))
			return ok
		}, nil
	}
	var re strings.Builder
	re.WriteString("^")
	for i := 0; i < len(pattern); i++ {
		switch c := pattern[i]; {
		case strings.HasPrefix(pattern[i:], "**/"):
			re.WriteString("(?:.*/)?")
			i += 2
		case strings.HasPrefix(pattern[i:], "**"):
			re.WriteString(".*")
			i++
		case c == '*':
			re.WriteString("[^/]*")
		case c == '?':
			re.WriteString("[^/]")
		default:
			_, size := utf8.DecodeRuneInString(pattern[i:])
			re.WriteString(regexp.QuoteMeta(pattern[i : i+size]))
			i += size - 1
		}
	}
	re.WriteString("$")
	compiled, err := regexp.Compile(re.String())
	if err != nil {
		return nil, fmt.Errorf("the pattern %q is not valid", pattern)
	}
	return compiled.MatchString, nil
}

// clip shortens text to at most n characters.
func clip(text string, n int) string {
	if utf8.RuneCountInString(text) <= n {
		return text
	}
	return string([]rune(text)[:n]) + "…"
}

// trimPartialRune drops a character cut off at the end of a sample, so the sample can be checked as UTF-8.
func trimPartialRune(b []byte) []byte {
	for i := 0; i < utf8.UTFMax && len(b) > 0; i++ {
		if utf8.Valid(b) {
			return b
		}
		b = b[:len(b)-1]
	}
	return b
}
