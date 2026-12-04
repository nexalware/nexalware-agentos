package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPagesKeepHeadingsCodeAndLinks(t *testing.T) {
	base, _ := url.Parse("https://docs.example.com/guide/start.html")
	p := readPage([]byte(`<html><head><title>Start</title></head><body>
<h1>Install</h1><p>Run <code>pip install x</code> first. See <a href="api.html#top">the API</a> or <a href="https://other.org/">elsewhere</a>.</p>
<pre><code>import x
    x.go()   # indented
</code></pre><a href="javascript:evil()">bad</a><a href="#same">jump</a><a href="api.html"><img src=i.png></a>
<table><tr><th>Name</th><th>Use</th></tr><tr><td>go</td><td>runs</td></tr></table></body></html>`), base)
	for _, want := range []string{"# Install", "Run `pip install x` first.", "[the API](https://docs.example.com/guide/api.html)",
		"[elsewhere](https://other.org/)", "```\nimport x\n    x.go()   # indented\n```", "| Name | Use", "| go | runs", "bad", "jump"} {
		if !strings.Contains(p.text, want) {
			t.Errorf("text lacks %q:\n%s", want, p.text)
		}
	}
	if strings.Contains(p.text, "javascript") || strings.Contains(p.text, "[](") {
		t.Errorf("text holds a bad or empty link:\n%s", p.text)
	}
	if len(p.links) != 1 || p.links[0].String() != "https://docs.example.com/guide/api.html" {
		t.Errorf("links on the site = %v", p.links)
	}
	text, part, parts := partOf(strings.Repeat("line of text\n", 100), 2, 500)
	if part != 2 || parts < 3 || !strings.HasPrefix(text, "line") || len(text) > 500 {
		t.Errorf("part %d of %d = %q", part, parts, text)
	}
	if _, part, _ := partOf("short", 9, 500); part != 1 {
		t.Errorf("a part past the end = %d", part)
	}
}

// site serves a small documentation site with a robots.txt.
func site(t *testing.T) *httptest.Server {
	pages := map[string]string{
		"/docs/":       `<title>Home</title><a href="/docs/a.html">A</a> <a href="/docs/b.html">B</a> <a href="/blog/x.html">Blog</a> <a href="/docs/private/p.html">P</a> <a href="/docs/file.zip">Zip</a>`,
		"/docs/a.html": `<title>A</title><h2>Alpha</h2><a href="/docs/c.html">C</a>`,
		"/docs/b.html": `<title>B</title><p>Beta</p>`,
		"/docs/c.html": `<title>C</title><p>Gamma</p>`,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			_, _ = w.Write([]byte("User-agent: *\nDisallow: /docs/private/\n"))
			return
		}
		body, ok := pages[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server
}

func TestReadSiteStaysInItsPart(t *testing.T) {
	server := site(t)
	out, err := readSite(t.Context(), guardedClient(onlyPort(server)), server.URL+"/docs/", 10)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Pages []sitePage `json:"pages"`
		Read  int        `json:"read"`
	}
	_ = json.Unmarshal([]byte(out), &got)
	var titles []string
	for _, p := range got.Pages {
		titles = append(titles, p.Title)
	}
	if strings.Join(titles, ",") != "Home,A,B,C" || !strings.Contains(got.Pages[1].Text, "## Alpha") {
		t.Errorf("read %v: %s", titles, out)
	}
	two, _ := readSite(t.Context(), guardedClient(onlyPort(server)), server.URL+"/docs/", 2)
	if !strings.Contains(two, `"read":2`) || !strings.Contains(two, "not_read") {
		t.Errorf("limited read = %s", two)
	}
}

func TestWebSearchUsesAModelFirstThenSearXNG(t *testing.T) {
	s := sessionIn(t, t.TempDir())
	tool := func() Tool {
		made, err := buildWebSearch(json.RawMessage("{}"), Policy{}, s)
		if err != nil {
			t.Fatal(err)
		}
		return made[0]
	}
	s.SetSearch(func(_ context.Context, q string) (SearchAnswer, error) {
		return SearchAnswer{Summary: "Go 1.27 is out: " + q, Sources: []SearchSource{{URL: "https://go.dev", Title: "Go"}}}, nil
	})
	out, err := tool().Run(t.Context(), json.RawMessage(`{"query":"go release"}`))
	if err != nil || !strings.Contains(out, "Go 1.27 is out: go release") || !strings.Contains(out, "model's own web search") || !s.webRead() {
		t.Errorf("model search = %s, %v", out, err)
	}

	searx := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("format") != "json" {
			http.Error(w, "no", http.StatusForbidden)
			return
		}
		fmt.Fprintf(w, `{"results":[{"url":"https://a.org","title":"A","content":"about %s"}]}`, r.URL.Query().Get("q"))
	}))
	defer searx.Close()
	t.Setenv("NEXALWARE_SEARXNG_URL", searx.URL)
	s.SetSearch(func(context.Context, string) (SearchAnswer, error) { return SearchAnswer{}, ErrNoModelSearch })
	out, err = tool().Run(t.Context(), json.RawMessage(`{"query":"soil"}`))
	if err != nil || !strings.Contains(out, "about soil") || !strings.Contains(out, "SearXNG") {
		t.Errorf("SearXNG search = %s, %v", out, err)
	}
	t.Setenv("NEXALWARE_SEARXNG_URL", "http://127.0.0.1:1")
	if _, err := tool().Run(t.Context(), json.RawMessage(`{"query":"soil"}`)); err == nil || !strings.Contains(err.Error(), "searxng install") {
		t.Errorf("no search at all: %v", err)
	}
	t.Setenv("NEXALWARE_SEARXNG_URL", "http://example.com")
	if _, err := tool().Run(t.Context(), json.RawMessage(`{"query":"soil"}`)); err == nil || !strings.Contains(err.Error(), "this computer") {
		t.Errorf("a remote SearXNG was used: %v", err)
	}
	s.SetSearch(func(context.Context, string) (SearchAnswer, error) {
		return SearchAnswer{}, errors.New("provider down")
	})
	if _, err := tool().Run(t.Context(), json.RawMessage(`{"query":"soil"}`)); err == nil || !strings.Contains(err.Error(), "provider down") {
		t.Errorf("a failing model search: %v", err)
	}
}

func TestChangesAskAfterTheWebWasRead(t *testing.T) {
	dir := t.TempDir()
	s := sessionIn(t, dir)
	write := byName(fileTools(s))["write_file"]
	if len(needsOf(t, write, `{"path":"a.txt","content":"x"}`)) != 0 {
		t.Fatal("the starting folder asked before the web was read")
	}
	s.markWeb()
	needs := needsOf(t, write, `{"path":"a.txt","content":"x"}`)
	if len(needs) != 1 || !strings.Contains(needs[0].Words, "read the web") {
		t.Fatalf("after the web = %+v", needs)
	}
	s.box.Store(int32(seatbelt))
	if needs := needsOf(t, byName(terminalTools(s))["run_command"], `{"command":"ls"}`); len(needs) != 1 || !strings.Contains(needs[0].Words, "read the web") {
		t.Errorf("a command after the web = %+v", needs)
	}
	s.Grant(needs)
	if len(s.Missing(needsOf(t, write, `{"path":"b.txt","content":"x"}`))) != 0 {
		t.Error("a yes for the task did not cover later changes")
	}
}

func TestAfterTheWebOnlyTheInternetAsksAgain(t *testing.T) {
	dir := t.TempDir()
	m := NewModule()
	m.dataDir = filepath.Join(t.TempDir(), ".nexalware")
	_, real := (&Session{}).resolve(dir)
	if err := WriteSaved(m.dataDir, []Saved{{Agent: "worker", Kind: NeedDelete, Place: real, Words: "delete files in it"}}); err != nil {
		t.Fatal(err)
	}
	s, err := m.Open(dir, "worker")
	if err != nil {
		t.Fatal(err)
	}
	s.temp = nil
	t.Cleanup(s.Close)
	write(t, filepath.Join(dir, "a.txt"), "x")
	remove := byName(fileTools(s))["delete"]
	_, other := s.resolve(t.TempDir())
	s.Grant([]Need{{Kind: NeedNetwork, Place: "internet"}, {Kind: NeedChange, Place: other}})

	s.markWeb()

	if missing := s.Missing(needsOf(t, remove, `{"path":"a.txt"}`)); len(missing) != 0 {
		t.Errorf("an always answer asked again after the web: %+v", missing)
	}
	if !slices.Contains(s.changeFolders(), other) {
		t.Error("a folder allowed for the task asked again after the web")
	}
	if s.networkAllowed() {
		t.Error("commands kept the internet allowed before the web was read")
	}
	internet := s.Missing([]Need{{Kind: NeedNetwork, Place: "internet", Words: "let commands use the internet"}})
	if len(internet) != 1 || !strings.Contains(internet[0].Words, "read the web since") {
		t.Fatalf("the internet did not ask again, saying why: %+v", internet)
	}
	if needs := needsOf(t, byName(fileTools(s))["write_file"], `{"path":"c.txt","content":"x"}`); !CanSave(needs) {
		t.Errorf("changing the starting folder after the web cannot be answered always: %+v", needs)
	}
	s.Grant(internet)
	if !s.networkAllowed() {
		t.Error("a yes after the web did not cover the rest of the task")
	}
}

func TestAnAlwaysForTheInternetHoldsAfterTheWeb(t *testing.T) {
	m := NewModule()
	m.dataDir = filepath.Join(t.TempDir(), ".nexalware")
	if err := WriteSaved(m.dataDir, []Saved{{Agent: "worker", Kind: NeedNetwork, Place: "internet", Words: "let commands use the internet"}}); err != nil {
		t.Fatal(err)
	}
	s, err := m.Open(t.TempDir(), "worker")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	s.markWeb()
	if !s.networkAllowed() {
		t.Error("an always answer for the internet asked again after the web")
	}
}

func TestPDFsAreRead(t *testing.T) {
	if _, err := exec.LookPath("pdftotext"); err != nil {
		t.Skip("pdftotext is not installed")
	}
	pdf := "%PDF-1.4\n1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj 2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj " +
		"3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 300 100]/Contents 4 0 R/Resources<</Font<</F1 5 0 R>>>>>>endobj " +
		"4 0 obj<</Length 44>>stream\nBT /F1 18 Tf 20 40 Td (Hello PDF) Tj ET\nendstream endobj " +
		"5 0 obj<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>endobj\ntrailer<</Root 1 0 R>>\n%%EOF"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		_, _ = w.Write([]byte(pdf))
	}))
	defer server.Close()
	got, err := getPage(t.Context(), guardedClient(onlyPort(server)), server.URL+"/a.pdf")
	if err != nil || !strings.Contains(got.text, "Hello PDF") {
		t.Errorf("pdf = %q, %v", got.text, err)
	}
}
