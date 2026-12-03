package main

import (
	"errors"
	"io/fs"
	"os"

	"github.com/nexalware/agentos/engine/internal/kernel"
	"github.com/nexalware/agentos/engine/internal/modules/actions"
	"github.com/nexalware/agentos/engine/internal/modules/agents"
	"github.com/nexalware/agentos/engine/internal/modules/memory"
	"github.com/nexalware/agentos/engine/internal/modules/models"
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

# A model catalog of your own instead of the built-in one.
# catalog = "models.toml"

# Models of your own join the built-in list, and models marked unavailable are
# never used. "nexalware agentos models check" adds both for you at the end of
# this file; you can also write them yourself:
#
# [[models.chat]]
# model = "ollama/qwen3:8b"
# tier = "small"                  # frontier, standard or small
# context_window = 40960
# features = ["tools"]            # only once it passed: nexalware agentos models check
# price = { input = 0, output = 0 }
#
# [[models.unavailable]]
# model = "groq/old-model"
# reason = "groq stopped offering it"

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

# Named voices. Use the name from code, e.g. audio.speak(text, voice="alisa").
# The voices are tried in order; model is optional.
#
# [models.voices.alisa]
# use = [
#   { voice = "diana", model = "groq/canopylabs/orpheus-v1-english" },
#   { voice = "nova", model = "openai/gpt-4o-mini-tts" },
# ]

[agents]
# How many agents may run at once; more are refused as busy, never slowed down.
# max_runs = 256

[memory]
# Where agents with memory keep each conversation: sqlite, postgres, or none.
# none keeps nothing after a run ends. Delete a conversation with agent.forget(thread).
# store = "sqlite"

# The SQLite file, readable only by the engine's user.
# path = ".nexalware/agentos.db"

# For postgres: the name of the variable in .env that holds the database address.
# url_env = "MEMORY_DATABASE_URL"

# The newest messages kept per conversation; older ones are deleted.
# max_messages_per_thread = 1000

[actions]
# The permanent record of every sensitive action agents take, such as payments.
# It cannot be turned off. Review it with: nexalware agentos actions
# store = "sqlite"
# path = ".nexalware/agentos.db"
# url_env = "ACTIONS_DATABASE_URL"
`

// otherModules are the engine's modules besides models, so reading nexalware.toml accepts their sections.
func otherModules() []kernel.Module {
	mem, log := memory.NewModule(), actions.NewModule()
	return []kernel.Module{mem, log, agents.NewModule(models.NewModule(), mem, log)}
}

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
