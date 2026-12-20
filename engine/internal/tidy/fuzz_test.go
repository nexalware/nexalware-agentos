package tidy

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func FuzzText(f *testing.F) {
	for _, seed := range []string{`[{"a":1,"b":"x"},{"a":2,"b":"y"},{"a":3,"b":"z"}]`, `{"a":[{"b":null},{"b":{}},{"c":1e999}]}`, `[[[`, `"ọ|\n"`} {
		f.Add(seed)
	}
	padding := strings.Repeat("x", minChars)
	f.Fuzz(func(t *testing.T, value string) {
		in := `{"padding":"` + padding + `","value":` + value + `}`
		if out := Text(in); len(out) > len(in) {
			t.Fatalf("the result grew from %d to %d characters", len(in), len(out))
		}
	})
}

func FuzzCut(f *testing.F) {
	f.Add("Ẹ káàbọ̀", 2)
	f.Add("", -1)
	f.Add("\x80\x80\x80\x80\x80\x80", 5)
	f.Fuzz(func(t *testing.T, text string, size int) {
		out := Cut(text, size)
		if !strings.HasPrefix(text, out) || len(out) > max(size, 0) || utf8.ValidString(text) && !utf8.ValidString(out) {
			t.Fatalf("%q was cut to %q", text, out)
		}
		if len(text) > size && size >= utf8.UTFMax && out == "" {
			t.Fatalf("nothing is left of %q", text)
		}
	})
}
