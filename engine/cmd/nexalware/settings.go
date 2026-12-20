package main

import (
	"errors"
	"io/fs"
	"os"

	"github.com/nexalware/nexalware-agentos/engine/internal/kernel"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/actions"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/agents"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/memory"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/tools"
)

const settingsTemplate = `# Nexalware AgentOS settings for this computer.
#
# You do not need to change anything here: every setting is listed at its
# default, and lines starting with # are off. Settings for your app belong in
# your code, e.g. Agent(...), MCP(...) or toolbox.computer(...). This file is the
# computer owner's last word: rules every program on this computer must follow.
#
# To change a setting:
#   1. Remove the # at the start of its line.
#   2. Change the value.
#   3. Save. The engine uses it on the next request; no restart is needed,
#      except where a setting says so.
#
# Keys never go here; they stay in .env. This file holds no secrets, so commit it
# and your whole team shares the same behaviour.


# ── What agents may do ────────────────────────────────────────────────────────

[tools.permissions]
# Agents already ask before deleting, installing, using the internet from a
# command, or changing files outside the folder they started in. Here you can
# make more things ask first, or forbid them on this computer.
#
# The kinds of things a tool can touch: files, network, screen, clipboard,
# commands, money, messages and mcp (tools from MCP servers).

# Tools that touch any of these ask a person first.
# ask_first = ["screen", "clipboard", "money", "messages"]

# Tools that touch any of these are never used on this computer, e.g. ["money"].
# never = []

# Agents never work outside these folders, even if someone says yes.
# agents_can_only_use = ["~/projects"]

[tools.mcp]
# MCP servers give agents tools made by others, such as GitHub's or Slack's.

# false turns MCP servers off on this computer.
# allowed = true

# Where the browser comes back after someone signs in to an MCP server. Empty uses
# port 47619 on this computer, or the next free port up to 47628 when another
# program has it. Set it for an app on a server (then finish signing in with
# finish_sign_in in your code).
# sign_in_return_address = "http://127.0.0.1:47619/nexalware/signed-in"


# ── Models ────────────────────────────────────────────────────────────────────

[models]
# Models to try, in order, when the one asked for fails. Empty lets the engine
# choose models of the same quality.
# fallback_models = ["groq/openai/gpt-oss-120b", "anthropic/claude-haiku-5-5"]

# Let the engine download missing Ollama models by itself. Off, so nothing large
# is downloaded unless you ask: nexalware agentos ollama pull
# download_missing_ollama_models = false

# How long requests may take, and when a failing provider is skipped:

# Seconds one request may take in total, every fallback included.
# timeout_seconds = 60

# Seconds each try but the last may take before the next model is tried.
# attempt_timeout_seconds = 30

# Seconds a streamed reply may keep going after its first words.
# longest_reply_seconds = 600

# Failures in a row before a provider is skipped, and for how many seconds.
# skip_provider_after_failures = 5
# skip_provider_for_seconds = 30

# The dearest model the engine may choose by itself, in US dollars per million tokens
# it writes. Dearer models are used only when your code names them.
# most_per_million_output_tokens = 25

# A model catalog of your own instead of the built-in one.
# catalog = "models.toml"

# Your own models join the built-in list, and models marked unavailable are never
# used. "nexalware agentos models check" adds both at the end of this file; you
# can also write them yourself:
#
# [[models.chat]]
# model = "ollama/qwen3:8b"
# tier = "small"                   # premium, frontier, standard or small
# context_window = 40960
# features = ["tools", "commands"] # only what it passed: nexalware agentos models check
# price = { input = 0, output = 0 }
#
# [[models.unavailable]]
# model = "groq/old-model"
# reason = "groq stopped offering it"

# Providers. With none listed here, every provider whose key (or, for Ollama,
# address) is in .env is used. Listing any here uses only those listed.
#
# [models.providers.anthropic]                 # built-in kinds: openai, groq, anthropic, ollama
# api_key_env = "ANTHROPIC_API_KEY"
#
# [models.providers.company-llm]               # any OpenAI-compatible server, e.g. vLLM
# kind = "openai_compatible"
# base_url = "https://llm.example.internal/v1"
# api_key_env = "COMPANY_LLM_KEY"
# default_max_tokens = 4096

# Named voices. Use the name in code, e.g. audio.speak(text, voice="alisa").
# The voices are tried in order; model is optional.
#
# [models.voices.alisa]
# use = [
#   { voice = "diana", model = "groq/canopylabs/orpheus-v1-english" },
#   { voice = "nova", model = "openai/gpt-4o-mini-tts" },
# ]


# ── Memory ────────────────────────────────────────────────────────────────────

[memory]
# Where agents with memory keep each conversation: sqlite, postgres, or none.
# none keeps nothing after a run ends. Delete one with agent.forget(thread).
# store = "sqlite"

# The newest messages kept per conversation; older ones are deleted.
# max_messages_per_thread = 1000

# For sqlite: the file, readable only by the engine's user.
# path = ".nexalware/agentos.db"

# For postgres: the name of the variable in .env that holds the database address.
# database_address_in_env = "MEMORY_DATABASE_URL"


# ── Agents ────────────────────────────────────────────────────────────────────

[agents]
# How many agents may run at once; more are refused as busy, never slowed down.
# most_agents_at_once = 256

# The most crew agents any agent may run at once for big tasks; 0 turns crew agents off.
# Unset lets each agent choose (4 by default, at most 16).
# crew_agents = 4

# Keep each service's most-used tools ready, so agents search less. A tool counts once 5 different
# users ran it; only its name and scrambled user labels are kept, never messages or results.
# keep_most_used_tools_ready = true


# ── Advanced ──────────────────────────────────────────────────────────────────

[engine]
# Where the engine listens. Another computer may connect only over tcp, and only
# when NEXALWARE_ENGINE_TOKEN is set in .env. Needs: nexalware agentos engine restart
# listen = "unix:.nexalware/engine.sock"

# The name of the variable in .env that holds the engine token.
# token_env = "NEXALWARE_ENGINE_TOKEN"

[actions]
# The permanent record of every sensitive action agents take, such as payments.
# It cannot be turned off. Review it with: nexalware agentos actions list
# store = "sqlite"
# path = ".nexalware/agentos.db"
# database_address_in_env = "ACTIONS_DATABASE_URL"
`

// otherModules are the engine's modules besides models, so reading nexalware.toml accepts their sections.
func otherModules() []kernel.Module {
	mem, log, box := memory.NewModule(), actions.NewModule(), tools.NewModule()
	return []kernel.Module{mem, log, box, agents.NewModule(models.NewModule(), mem, log, box)}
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
