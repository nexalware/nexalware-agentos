package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// sessionIn opens a session that starts in folder; temporary folders get no special treatment, since
// tests run in them.
func sessionIn(t *testing.T, folder string) *Session {
	t.Helper()
	m := NewModule()
	m.dataDir = filepath.Join(t.TempDir(), ".nexalware")
	s, err := m.Open(folder, "worker")
	if err != nil {
		t.Fatal(err)
	}
	s.temp = nil
	t.Cleanup(s.Close)
	return s
}

// byName indexes tools by name.
func byName(list []Tool) map[string]Tool {
	out := map[string]Tool{}
	for _, tool := range list {
		out[tool.Name] = tool
	}
	return out
}

// call runs a tool as the agent would without approval, and decodes its result.
func call(t *testing.T, tool Tool, arguments string) (map[string]any, error) {
	t.Helper()
	return callIn(t, t.Context(), tool, arguments)
}

// callApproved runs a tool as if the person approved this call.
func callApproved(t *testing.T, tool Tool, arguments string) (map[string]any, error) {
	t.Helper()
	return callIn(t, Approved(t.Context()), tool, arguments)
}

// callIn runs a tool in ctx and decodes its result.
func callIn(t *testing.T, ctx context.Context, tool Tool, arguments string) (map[string]any, error) {
	t.Helper()
	out, err := tool.Run(ctx, json.RawMessage(arguments))
	if err != nil {
		return nil, err
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(out), &decoded); err != nil {
		t.Fatalf("not JSON: %s", out)
	}
	return decoded, nil
}

// needsOf returns what a call needs.
func needsOf(t *testing.T, tool Tool, arguments string) []Need {
	t.Helper()
	needs, err := tool.Needs(json.RawMessage(arguments))
	if err != nil {
		t.Fatalf("%s %s: %v", tool.Name, arguments, err)
	}
	return needs
}

// write makes a file with content, and its folders.
func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// args encodes arguments.
func args(values map[string]any) string {
	out, _ := json.Marshal(values)
	return string(out)
}

// realPath follows links in a path, as the session does.
func realPath(t *testing.T, path string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestTheStartingFolderIsFreeAndOtherFoldersAsk(t *testing.T) {
	base := t.TempDir()
	project, videos := filepath.Join(base, "project"), filepath.Join(base, "videos")
	write(t, filepath.Join(project, "notes.md"), "plan")
	write(t, filepath.Join(videos, "trip.txt"), "clip")
	s := sessionIn(t, project)
	tools := byName(fileTools(s))

	if needs := needsOf(t, tools["write_file"], `{"path":"todo.md","content":"x"}`); len(needs) != 0 {
		t.Errorf("writing in the starting folder needs %v", needs)
	}
	if _, err := call(t, tools["write_file"], `{"path":"todo.md","content":"x"}`); err != nil {
		t.Fatal(err)
	}
	elsewhere := args(map[string]any{"path": filepath.Join(videos, "cut.txt"), "content": "cut"})
	needs := needsOf(t, tools["write_file"], elsewhere)
	if len(needs) != 1 || needs[0].Kind != NeedChange || needs[0].Place != realPath(t, videos) || !strings.Contains(needs[0].Words, "change files in") {
		t.Fatalf("writing elsewhere needs %+v", needs)
	}
	if _, err := call(t, tools["write_file"], elsewhere); err == nil || !strings.Contains(err.Error(), "approval") {
		t.Errorf("a write elsewhere without approval: %v", err)
	}
	if _, err := callApproved(t, tools["write_file"], elsewhere); err != nil {
		t.Errorf("an approved write elsewhere: %v", err)
	}
	s.Grant(needs)
	inside := args(map[string]any{"path": filepath.Join(videos, "sub", "more.txt"), "content": "more"})
	if missing := s.Missing(needsOf(t, tools["write_file"], inside)); len(missing) != 0 {
		t.Errorf("a folder inside an allowed one still asks: %v", missing)
	}
	if _, err := call(t, tools["write_file"], inside); err != nil {
		t.Errorf("a write inside an allowed folder: %v", err)
	}
	other := args(map[string]any{"path": filepath.Join(base, "other", "x.txt"), "content": "x"})
	if missing := s.Missing(needsOf(t, tools["write_file"], other)); len(missing) != 1 {
		t.Errorf("a new folder did not ask: %v", missing)
	}
	if missing := s.Missing(needsOf(t, tools["delete"], args(map[string]any{"path": filepath.Join(videos, "trip.txt")}))); len(missing) != 1 {
		t.Errorf("a yes to changing a folder also allowed deleting in it: %v", missing)
	}

	if runtime.GOOS != "windows" {
		if err := os.Symlink(videos, filepath.Join(project, "door")); err != nil {
			t.Fatal(err)
		}
		door := byName(fileTools(sessionIn(t, project)))["write_file"]
		needs := needsOf(t, door, `{"path":"door/x.txt","content":"x"}`)
		if len(needs) != 1 || needs[0].Place != realPath(t, videos) {
			t.Errorf("a write through a link is judged by where it leads: %+v", needs)
		}
		if _, err := call(t, door, `{"path":"door/x.txt","content":"x"}`); err == nil {
			t.Error("a write through a link to another folder did not ask")
		}
	}
}

func TestDeletingAsksAndGoesToTheTrash(t *testing.T) {
	project := t.TempDir()
	write(t, filepath.Join(project, "old", "a.txt"), "old")
	s := sessionIn(t, project)
	tools := byName(fileTools(s))
	needs := needsOf(t, tools["delete"], `{"path":"old"}`)
	if len(needs) != 1 || needs[0].Kind != NeedDelete || !strings.Contains(needs[0].Words, "delete ") {
		t.Fatalf("delete needs %+v", needs)
	}
	if _, err := call(t, tools["delete"], `{"path":"old"}`); err == nil {
		t.Fatal("a delete ran without asking")
	}
	if _, err := callApproved(t, tools["delete"], `{"path":"old"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(project, "old")); err == nil {
		t.Error("the folder is still there")
	}
	kept := realPath(t, project)
	trashed := filepath.Join(s.trash, strings.TrimPrefix(kept, filepath.VolumeName(kept)), "old", "a.txt")
	if content, err := os.ReadFile(trashed); err != nil || string(content) != "old" {
		t.Errorf("the trash holds %q, %v", content, err)
	}
	for _, whole := range []string{".", project, "~", "/"} {
		if _, err := tools["delete"].Needs(json.RawMessage(args(map[string]any{"path": whole}))); err == nil {
			t.Errorf("deleting %s was allowed to ask", whole)
		}
	}
}

func TestSecretsAndTheEnginesOwnFiles(t *testing.T) {
	project := t.TempDir()
	for name, content := range map[string]string{
		".env": "OPENAI_API_KEY=sk-secret", ".env.local": "KEY=secret", ".env.example": "OPENAI_API_KEY=",
		"server.pem": "-----BEGIN", "id_ed25519": "key", ".ssh/config": "Host x", "app/secrets.yaml": "token: secret",
		"readme.md": "no secret here", "nexalware.toml": "[models]", ".nexalware/agentos.db": "db",
	} {
		write(t, filepath.Join(project, name), content)
	}
	s := sessionIn(t, project)
	tools := byName(fileTools(s))
	for _, name := range []string{".env", ".env.local", "server.pem", "id_ed25519", ".ssh/config", "app/secrets.yaml"} {
		arguments := args(map[string]any{"path": name})
		needs := needsOf(t, tools["read_file"], arguments)
		if len(needs) != 1 || needs[0].Kind != NeedSecret || !strings.Contains(needs[0].Words, "keys or passwords") {
			t.Errorf("read %s needs %+v", name, needs)
		}
		if _, err := call(t, tools["read_file"], arguments); err == nil {
			t.Errorf("%s was read without asking", name)
		}
		s.Grant(needs)
		if len(s.Missing(needs)) != 1 {
			t.Errorf("%s stopped asking after a yes for the run", name)
		}
	}
	if out, err := callApproved(t, tools["read_file"], `{"path":".env.local"}`); err != nil || out["text"] != "KEY=secret" {
		t.Errorf("an approved read of a secret: %v, %v", out, err)
	}
	if out, err := call(t, tools["read_file"], `{"path":".env.example"}`); err != nil || out["text"] != "OPENAI_API_KEY=" {
		t.Errorf(".env.example: %v, %v", out, err)
	}
	for _, c := range []struct{ tool, args string }{
		{"read_file", `{"path":"nexalware.toml"}`}, {"read_file", `{"path":".nexalware/agentos.db"}`},
		{"write_file", `{"path":"nexalware.toml","content":"x"}`}, {"delete", `{"path":".nexalware"}`},
		{"write_file", args(map[string]any{"path": filepath.Join(s.engine, "x"), "content": "x"})},
	} {
		if _, err := tools[c.tool].Needs(json.RawMessage(c.args)); err == nil || !strings.Contains(err.Error(), "belongs to the engine") {
			t.Errorf("%s %s: %v", c.tool, c.args, err)
		}
	}
	found, err := call(t, tools["search_text"], `{"text":"secret"}`)
	if err != nil {
		t.Fatal(err)
	}
	if matches := found["matches"].([]any); len(matches) != 1 {
		t.Errorf("search_text looked inside secrets: %v", matches)
	}
}

func TestReadingInPartsAndManyAtOnce(t *testing.T) {
	dir := t.TempDir()
	var lines []string
	for i := 1; i <= 10; i++ {
		lines = append(lines, "line "+string(rune('0'+i%10)))
	}
	write(t, filepath.Join(dir, "long.txt"), strings.Join(lines, "\n"))
	write(t, filepath.Join(dir, "photo.jpg"), "\xff\xd8\xff\x00\x10JFIF")
	write(t, filepath.Join(dir, "b.txt"), "bee")
	tools := byName(fileTools(sessionIn(t, dir)))
	read := tools["read_file"]
	out, err := call(t, read, `{"path":"long.txt","start_line":3,"max_lines":2}`)
	if err != nil || out["text"] != "line 3\nline 4\n" || out["end_line"] != 4.0 || out["more"] == nil {
		t.Errorf("part = %v, %v", out, err)
	}
	if _, err := call(t, read, `{"path":"long.txt","start_line":50}`); err == nil || !strings.Contains(err.Error(), "only 10 lines") {
		t.Errorf("past the end: %v", err)
	}
	if _, err := call(t, read, `{"path":"photo.jpg"}`); err == nil || !strings.Contains(err.Error(), "not a text file") {
		t.Errorf("binary: %v", err)
	}
	if _, err := call(t, read, `{"path":"missing.txt"}`); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("missing: %v", err)
	}
	many, err := call(t, tools["read_files"], `{"paths":["b.txt","missing.txt","long.txt"]}`)
	if err != nil {
		t.Fatal(err)
	}
	files := many["files"].([]any)
	if files[0].(map[string]any)["text"] != "bee" || files[1].(map[string]any)["error"] == nil || files[2].(map[string]any)["end_line"] != 10.0 {
		t.Errorf("read_files = %v", files)
	}
}

func TestListFindAndSearch(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "src", "app", "test_main.py"), "def test():\n    assert Total() == 3\n")
	write(t, filepath.Join(dir, "src", "app", "main.py"), "def total():\n    return 3\n")
	write(t, filepath.Join(dir, "node_modules", "lib", "test_x.py"), "total")
	write(t, filepath.Join(dir, "README.md"), "Total of everything")
	tools := byName(fileTools(sessionIn(t, dir)))

	listed, err := call(t, tools["list_folder"], `{"depth":3}`)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, e := range listed["entries"].([]any) {
		paths = append(paths, e.(map[string]any)["path"].(string))
	}
	if strings.Join(paths, ",") != "node_modules,src,src/app,src/app/main.py,src/app/test_main.py,README.md" {
		t.Errorf("tree = %v", paths)
	}
	byPath, _ := call(t, tools["find_files"], `{"pattern":"src/**/test_*.py"}`)
	if files := byPath["files"].([]any); len(files) != 1 || !strings.HasSuffix(files[0].(string), "app/test_main.py") {
		t.Errorf("find by path = %v", files)
	}
	named, _ := call(t, tools["find_files"], `{"pattern":"*.py"}`)
	if files := named["files"].([]any); len(files) != 2 {
		t.Errorf("find by name skipped nothing or missed files: %v", files)
	}
	found, _ := call(t, tools["search_text"], `{"text":"total","file_pattern":"*.py"}`)
	if matches := found["matches"].([]any); len(matches) != 2 {
		t.Errorf("case-insensitive search = %v", matches)
	}
	exact, _ := call(t, tools["search_text"], `{"text":"Total","case_sensitive":true}`)
	if matches := exact["matches"].([]any); len(matches) != 2 {
		t.Errorf("case-sensitive search = %v", matches)
	}
	pattern, _ := call(t, tools["search_text"], `{"text":"def \\w+\\(\\)","regex":true}`)
	if matches := pattern["matches"].([]any); len(matches) != 2 {
		t.Errorf("regex search = %v", matches)
	}
	if _, err := call(t, tools["search_text"], `{"text":"(","regex":true}`); err == nil {
		t.Error("a broken regular expression was accepted")
	}
}

func TestWritingEditingAndChangingManyFiles(t *testing.T) {
	dir := t.TempDir()
	tools := byName(fileTools(sessionIn(t, dir)))
	for name, tool := range tools {
		changes := !strings.HasPrefix(name, "read") && name != "list_folder" && name != "find_files" && name != "search_text"
		if tool.Changes != changes || tool.Touches != "files" || tool.Needs == nil {
			t.Errorf("%s = changes %v, touches %q", name, tool.Changes, tool.Touches)
		}
	}
	out, err := call(t, tools["write_file"], `{"path":"drafts/today.md","content":"one\ntwo\ntwo\n"}`)
	if err != nil || out["created"] != true {
		t.Fatalf("write = %v, %v", out, err)
	}
	if _, err := call(t, tools["edit_file"], `{"path":"drafts/today.md","old_text":"two","new_text":"2"}`); err == nil || !strings.Contains(err.Error(), "2 times") {
		t.Errorf("an ambiguous edit: %v", err)
	}
	if out, err := call(t, tools["edit_file"], `{"path":"drafts/today.md","old_text":"two","new_text":"2","replace_all":true}`); err != nil || out["replaced"] != 2.0 {
		t.Errorf("replace_all = %v, %v", out, err)
	}
	if _, err := call(t, tools["edit_file"], `{"path":"drafts/today.md","old_text":"one\n","new_text":"1\n"}`); err != nil {
		t.Fatal(err)
	}
	if content, _ := os.ReadFile(filepath.Join(dir, "drafts", "today.md")); string(content) != "1\n2\n2\n" {
		t.Errorf("content = %q", content)
	}
	if leftovers, _ := filepath.Glob(filepath.Join(dir, "drafts", ".nexalware-*")); len(leftovers) > 0 {
		t.Errorf("temporary files were left: %v", leftovers)
	}

	write(t, filepath.Join(dir, "a.go"), "package a // old")
	failing := `{"changes":[{"path":"a.go","old_text":"old","new_text":"new"},{"path":"b.go","content":"package b"},` +
		`{"path":"drafts/today.md","old_text":"missing","new_text":"x"}]}`
	if _, err := call(t, tools["edit_files"], failing); err == nil || !strings.Contains(err.Error(), "No file was changed") {
		t.Errorf("a failing change: %v", err)
	}
	if content, _ := os.ReadFile(filepath.Join(dir, "a.go")); string(content) != "package a // old" {
		t.Errorf("a file changed although another change failed: %q", content)
	}
	if _, err := os.Stat(filepath.Join(dir, "b.go")); err == nil {
		t.Error("a file was made although another change failed")
	}
	working := `{"changes":[{"path":"a.go","old_text":"old","new_text":"new"},{"path":"b.go","content":"package b"}]}`
	if out, err := call(t, tools["edit_files"], working); err != nil || len(out["changed"].([]any)) != 2 {
		t.Fatalf("edit_files = %v, %v", out, err)
	}
	if content, _ := os.ReadFile(filepath.Join(dir, "a.go")); string(content) != "package a // new" {
		t.Errorf("a.go = %q", content)
	}

	if _, err := call(t, tools["copy"], `{"from":"a.go","to":"b.go"}`); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("copy over a file without replace: %v", err)
	}
	if _, err := call(t, tools["copy"], `{"from":"drafts","to":"copies/drafts"}`); err != nil {
		t.Fatal(err)
	}
	if content, _ := os.ReadFile(filepath.Join(dir, "copies", "drafts", "today.md")); string(content) != "1\n2\n2\n" {
		t.Errorf("the copy holds %q", content)
	}
	if _, err := call(t, tools["move"], `{"from":"a.go","to":"b.go","replace":true}`); err != nil {
		t.Fatal(err)
	}
	if content, _ := os.ReadFile(filepath.Join(dir, "b.go")); string(content) != "package a // new" {
		t.Errorf("after the move b.go = %q", content)
	}
	if _, err := os.Stat(filepath.Join(dir, "a.go")); err == nil {
		t.Error("the moved file is still where it was")
	}
	if _, err := call(t, tools["move"], `{"from":"copies","to":"copies/inner"}`); err == nil {
		t.Error("a folder was moved into itself")
	}
	if _, err := call(t, tools["make_folder"], `{"path":"x/y/z"}`); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(dir, "x", "y", "z")); err != nil || !info.IsDir() {
		t.Error("the folder was not made")
	}
}

func TestSessionsAndAskSettings(t *testing.T) {
	m := NewModule()
	for _, folder := range []string{"relative/path", filepath.Join(t.TempDir(), "missing")} {
		if _, err := m.Open(folder, "worker"); err == nil {
			t.Errorf("%s was accepted", folder)
		}
	}
	home, _ := os.UserHomeDir()
	if s, err := m.Open(home, "worker"); err != nil || s.free {
		t.Errorf("the home folder is free to change: %v", err)
	}
	if s, err := m.Open(filepath.VolumeName(home)+string(filepath.Separator), "worker"); err != nil || s.free {
		t.Errorf("the whole disk is free to change: %v", err)
	}
	s := sessionIn(t, t.TempDir())
	if got := s.tilde(filepath.Join(home, "Videos", "trip")); got != "~/Videos/trip" {
		t.Errorf("tilde = %q", got)
	}
	about := s.Describe()
	for _, want := range []string{"System:", "Today is", "Starting folder:", "files here may be changed without asking"} {
		if !strings.Contains(about, want) {
			t.Errorf("the description lacks %q:\n%s", want, about)
		}
	}
	if strings.Contains(about, home) {
		t.Errorf("the description names the home folder:\n%s", about)
	}

	everything, err := asking(fileTools)(json.RawMessage(`{"ask":"everything"}`), Policy{}, s)
	if err != nil || !byName(everything)["read_file"].AsksFirst {
		t.Errorf("ask everything: %v", err)
	}
	nothing, err := asking(fileTools)(json.RawMessage(`{"ask":"nothing"}`), Policy{}, s)
	if err != nil {
		t.Fatal(err)
	}
	if needs := needsOf(t, byName(nothing)["delete"], `{"path":"x.txt"}`); len(needs) != 0 {
		t.Errorf("ask nothing still asks to delete: %v", needs)
	}
	if needs := needsOf(t, byName(nothing)["read_file"], `{"path":".env"}`); len(needs) != 1 {
		t.Errorf("ask nothing stopped asking about secrets: %v", needs)
	}
	for _, bad := range []string{`{"ask":"sometimes"}`, `{"folders":["~"]}`} {
		if _, err := asking(fileTools)(json.RawMessage(bad), Policy{}, s); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
	list, err := m.Build("computer", "", s)
	if err != nil {
		t.Fatal(err)
	}
	all := byName(list)
	for _, name := range []string{"run_command", "start_command", "read_file", "edit_files", "delete", "web_fetch", "clock"} {
		if _, ok := all[name]; !ok {
			t.Errorf("computer lacks %s", name)
		}
	}
}
