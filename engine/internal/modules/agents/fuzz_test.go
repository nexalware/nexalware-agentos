package agents

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func FuzzSplitParts(f *testing.F) {
	for _, seed := range []string{"a\nb", strings.Repeat("ọ", 300), strings.Repeat("\x80", 400), strings.Repeat("line\n", 100)} {
		f.Add(seed, 200)
	}
	f.Fuzz(func(t *testing.T, text string, size int) {
		size = min(size, 4096)
		parts := splitParts(text, size)
		if strings.Join(parts, "") != text {
			t.Fatal("the parts are not the whole text")
		}
		for _, part := range parts {
			if utf8.ValidString(text) && !utf8.ValidString(part) {
				t.Fatalf("a character was cut in half: %q", part)
			}
		}
	})
}

func FuzzClean(f *testing.F) {
	f.Add("Ẹ káàbọ̀", 2)
	f.Add("  plain  ", 5)
	f.Fuzz(func(t *testing.T, text string, size int) {
		if size < 0 || size > 1000 || !utf8.ValidString(text) {
			return
		}
		if out := clean(text, size); len(out) > size || !utf8.ValidString(out) {
			t.Fatalf("%q was cut to %q", text, out)
		}
	})
}

func FuzzSummary(f *testing.F) {
	f.Add("a", "ọ")
	f.Fuzz(func(t *testing.T, name, value string) {
		arguments, err := json.Marshal(map[string]string{name: strings.Repeat(value, 1+maxSummary/max(len(value), 1))})
		if err != nil {
			return
		}
		if text := summary("tool", string(arguments)); !utf8.ValidString(text) {
			t.Fatalf("a character was cut in half: %q", text[len(text)-12:])
		}
	})
}

func FuzzJoiner(f *testing.F) {
	f.Add("Báwo ni 👋", uint8(1))
	f.Add("plain", uint8(3))
	f.Fuzz(func(t *testing.T, text string, size uint8) {
		if !utf8.ValidString(text) {
			return
		}
		var joiner utf8Joiner
		var out strings.Builder
		step := max(int(size), 1)
		for rest := text; rest != ""; {
			n := min(step, len(rest))
			out.WriteString(joiner.add(rest[:n]))
			rest = rest[n:]
		}
		if out.String() != text {
			t.Fatalf("%q arrived as %q", text, out.String())
		}
	})
}
