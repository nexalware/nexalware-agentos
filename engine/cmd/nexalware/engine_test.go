package main

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// TestEngineSeesDotenvEditsMadeAfterTheCommandStarted checks that a key the
// command copied from .env, even an empty one, is not handed to the engine as
// if it came from the terminal, while a key really set in the terminal is.
func TestEngineSeesDotenvEditsMadeAfterTheCommandStarted(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile(".env", []byte("NEXALWARE_TEST_FROM_DOTENV=\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NEXALWARE_TEST_FROM_TERMINAL", "kept")
	os.Unsetenv("NEXALWARE_TEST_FROM_DOTENV")
	t.Cleanup(func() {
		os.Unsetenv("NEXALWARE_TEST_FROM_DOTENV")
		terminalEnv = nil
	})

	loadDotenv()
	if _, set := os.LookupEnv("NEXALWARE_TEST_FROM_DOTENV"); !set {
		t.Fatal("the command itself should still see .env values")
	}

	env := engineProcess("nexalware-engine", defaultListen).Env
	if env == nil {
		t.Fatal("the engine would inherit every variable the command copied from .env")
	}
	if slices.ContainsFunc(env, func(kv string) bool { return strings.HasPrefix(kv, "NEXALWARE_TEST_FROM_DOTENV=") }) {
		t.Fatal("a key copied from .env reached the engine as a terminal variable, so later .env edits would be ignored")
	}
	if !slices.Contains(env, "NEXALWARE_TEST_FROM_TERMINAL=kept") {
		t.Fatal("a variable set in the terminal did not reach the engine")
	}
}
