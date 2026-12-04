package tools

import (
	"context"
	"encoding/json"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestWhatTheSystemMayAsk(t *testing.T) {
	if runtime.GOOS != "darwin" {
		if len(questions(`osascript -e 'tell application "Safari" to activate'`)) != 0 {
			t.Error("questions were found off macOS")
		}
		return
	}
	t.Setenv("__CFBundleIdentifier", "com.apple.Terminal")
	cases := map[string]string{
		`ls -la`: "",
		`osascript -e 'tell application "Safari" to activate'`:                      "automation:Safari",
		`osascript -e 'tell application "System Events" to keystroke "a"'`:          "automation:System Events,accessibility",
		`osascript -l JavaScript -e 'Application("Music").play()'`:                  "automation:Music",
		`screencapture -x shot.png`:                                                 "screen",
		`echo 'tell application "Safari"' > notes.txt`:                              "",
		`osascript -e "tell application \"Mail\" to count messages of inbox" && ls`: "automation:Mail",
	}
	for line, want := range cases {
		var keys []string
		for _, q := range questions(line) {
			keys = append(keys, q.key)
		}
		if got := strings.Join(keys, ","); got != want {
			t.Errorf("%s asks %q, want %q", line, got, want)
		}
	}
	if q := questions(`osascript -e 'tell application "Safari" to activate'`); q[0].asking != "let Terminal control Safari" ||
		!strings.Contains(q[0].settings, "Automation → Terminal") {
		t.Errorf("question = %+v", q[0])
	}
}

func TestInstallsAreNamedInPlainWords(t *testing.T) {
	for line, want := range map[string]string{
		"brew install ffmpeg":                        "ffmpeg with Homebrew",
		"python3 -m pip install requests rich":       "requests, rich with pip",
		"npm ci":                                     "the project's packages with npm",
		"npx create-vite@latest app --template x":    "create-vite@latest with npx",
		"cd web && pnpm add -D vitest":               "vitest with pnpm",
		"go install golang.org/x/tools/gopls@latest": "gopls@latest with Go",
		"ls": " with ",
	} {
		what, with := installing(line)
		if got := what + " with " + with; got != want {
			t.Errorf("%s = %q, want %q", line, got, want)
		}
	}
	s := sessionIn(t, t.TempDir())
	needs := needsOf(t, byName(terminalTools(s))["run_command"], `{"command":"brew install ffmpeg","network":true}`)
	if !slices.ContainsFunc(needs, func(n Need) bool {
		return n.Kind == NeedInstall && strings.HasPrefix(n.Words, "install ffmpeg with Homebrew")
	}) {
		t.Errorf("needs = %+v", needs)
	}
}

func TestTheSystemsNoIsRespected(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS asks in its own windows")
	}
	tools, _, _ := sandboxed(t)
	t.Setenv("__CFBundleIdentifier", "com.apple.Terminal")
	was := questionWait
	questionWait = 100 * time.Millisecond
	t.Cleanup(func() { questionWait = was })
	var mu sync.Mutex
	var told []string
	ctx := WithTell(t.Context(), func(m string) {
		mu.Lock()
		told = append(told, m)
		mu.Unlock()
	})
	fake := `osascript() { sleep 1; echo "execution error: Not authorized to send Apple events to Safari. (-1743)" >&2; return 1; }; ` +
		`osascript -e 'tell application "Safari" to activate'`
	out, err := tools["run_command"].Run(ctx, json.RawMessage(args(map[string]any{"command": fake})))
	if err != nil {
		t.Fatal(err)
	}
	var answer map[string]any
	_ = json.Unmarshal([]byte(out), &answer)
	note, _ := answer["note"].(string)
	if !strings.Contains(note, "control Safari") || !strings.Contains(note, "Privacy & Security → Automation") || !strings.Contains(note, "do not try again") {
		t.Errorf("note = %q", note)
	}
	mu.Lock()
	if len(told) != 2 || !strings.Contains(told[0], "please answer it") || !strings.Contains(told[0], "let Terminal control Safari") ||
		!strings.Contains(told[1], "did not let the agent control Safari") || !strings.Contains(told[1], "Automation") {
		t.Errorf("the person was told %q", told)
	}
	mu.Unlock()
	if _, err := tools["run_command"].Run(context.Background(), json.RawMessage(args(map[string]any{"command": fake}))); err == nil ||
		!strings.Contains(err.Error(), "do not try again") {
		t.Errorf("a refused question was asked again: %v", err)
	}
	quick := `osascript() { echo ok; }; osascript -e 'tell application "Notes" to activate'`
	if out, err := tools["run_command"].Run(context.Background(), json.RawMessage(args(map[string]any{"command": quick}))); err != nil || strings.Contains(out, "note") {
		t.Errorf("another app was blocked too: %s, %v", out, err)
	}
}

func TestThePersonIsThankedOnceMacOSHasItsAnswer(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS asks in its own windows")
	}
	tools, _, _ := sandboxed(t)
	t.Setenv("__CFBundleIdentifier", "com.apple.Terminal")
	was := questionWait
	questionWait = 100 * time.Millisecond
	t.Cleanup(func() { questionWait = was })
	var mu sync.Mutex
	var told []string
	ctx := WithTell(t.Context(), func(m string) {
		mu.Lock()
		told = append(told, m)
		mu.Unlock()
	})
	fake := `osascript() { sleep 1; echo ok; }; osascript -e 'tell application "Safari" to activate'`

	if _, err := tools["run_command"].Run(ctx, json.RawMessage(args(map[string]any{"command": fake}))); err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(told) != 2 || !strings.Contains(told[0], "please answer it") || !strings.Contains(told[1], "carrying on") {
		t.Errorf("the person was told %q", told)
	}
}
