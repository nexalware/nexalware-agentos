package dotenv

import (
	"strings"
	"testing"
)

func FuzzParse(f *testing.F) {
	for _, seed := range []string{"KEY=value", "export A = \"b c\" ", "# note\n\nB='x' # y", "=", "A=\"", "Ọ=1", "A=1\r\nB=2"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, content string) {
		values, err := Parse(strings.NewReader(content))
		if err != nil {
			return
		}
		for key, value := range values {
			if !keyPattern.MatchString(key) {
				t.Fatalf("%q was read as a name", key)
			}
			if strings.Contains(value, "\n") {
				t.Fatalf("%s took more than its line: %q", key, value)
			}
		}
	})
}
