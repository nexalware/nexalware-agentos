package dotenv

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	got, err := Parse(strings.NewReader(`
# comment
GROQ_API_KEY=gsk_123
export ANTHROPIC_API_KEY="sk-ant # not a comment"
OLLAMA_BASE_URL=http://127.0.0.1:11434/v1  # local
EMPTY=
SINGLE='quoted value'
`))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"GROQ_API_KEY":      "gsk_123",
		"ANTHROPIC_API_KEY": "sk-ant # not a comment",
		"OLLAMA_BASE_URL":   "http://127.0.0.1:11434/v1",
		"EMPTY":             "",
		"SINGLE":            "quoted value",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	if _, err := Parse(strings.NewReader("not a pair")); err == nil {
		t.Error("invalid line accepted")
	}
}

func TestLoadNeverOverridesTheEnvironment(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	os.WriteFile(path, []byte("NEXALWARE_TEST_SET=from-file\nNEXALWARE_TEST_UNSET=from-file\n"), 0o600)
	t.Setenv("NEXALWARE_TEST_SET", "from-env")

	if err := Load(path); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("NEXALWARE_TEST_SET") != "from-env" || os.Getenv("NEXALWARE_TEST_UNSET") != "from-file" {
		t.Errorf("set=%q unset=%q", os.Getenv("NEXALWARE_TEST_SET"), os.Getenv("NEXALWARE_TEST_UNSET"))
	}
	os.Unsetenv("NEXALWARE_TEST_UNSET")
	if err := Load(filepath.Join(t.TempDir(), "missing")); err != nil {
		t.Errorf("missing file: %v", err)
	}
}
