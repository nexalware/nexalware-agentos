package main

import (
	"errors"
	"io/fs"
	"os"
)

const settingsTemplate = `# Nexalware AgentOS engine settings.
#
# Every setting is listed with its default. Lines starting with # are off, so the
# engine uses the default. To change one, remove the # and edit the value; the
# engine picks it up on the next request. Keys never go here: they stay in .env.
# Unlike .env, this file is safe to commit, so your team shares the same behaviour.

[engine]
# Where the engine listens. Another machine may connect only over tcp, and only
# when NEXALWARE_ENGINE_TOKEN is set in .env. Needs: nexalware agentos engine restart
# listen = "unix:.nexalware/engine.sock"

# Name of the variable in .env that holds the engine token.
# token_env = "NEXALWARE_ENGINE_TOKEN"

[models]
# Seconds one request may take in total, every fallback included.
# timeout_seconds = 60

# Seconds each attempt but the last may take before the next model is tried.
# attempt_timeout_seconds = 30

# Seconds a streamed reply may run after its first text.
# stream_max_seconds = 600

# Models to try, in order, when the requested one fails. Empty lets the catalog
# choose models of the same tier.
# fallback_models = ["groq/openai/gpt-oss-120b", "anthropic/claude-haiku-5-5"]

# Failures in a row before a provider is skipped, and for how many seconds.
# circuit_failure_threshold = 5
# circuit_open_seconds = 30

# A model catalog of your own instead of the built-in one, e.g. to add models.
# catalog = "models.toml"

# Let the engine download missing Ollama models by itself. Off by default so
# nothing large is downloaded unless you ask: nexalware agentos ollama pull
# ollama_auto_pull = false

# Providers. With none listed here, every provider whose key (or, for Ollama,
# URL) is set in .env is used. Listing any here uses only those listed.
#
# [models.providers.anthropic]                 # built-in kinds: openai, groq, anthropic, ollama
# api_key_env = "ANTHROPIC_API_KEY"
#
# [models.providers.company-llm]               # any OpenAI-compatible server, e.g. vLLM
# kind = "openai_compatible"
# base_url = "https://llm.example.internal/v1"
# api_key_env = "COMPANY_LLM_KEY"
# default_max_tokens = 4096
`

// writeSettings creates nexalware.toml with every setting at its default, and reports
// whether it did; an existing file is never changed.
func writeSettings(path string) (bool, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	_, err = f.WriteString(settingsTemplate)
	return true, err
}
