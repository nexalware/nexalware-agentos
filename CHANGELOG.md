# Changelog

All notable changes to this project are listed here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow [Semantic Versioning](https://semver.org/).

## [Unreleased]

## [0.3.0] - 2026-12-20

Agents now work with many services and long requests: they find the right tools among hundreds, plan requests with several tasks, and explain in plain words what they want to do before you say yes. This release also has the fixes prepared for 0.2.2, which was never published.

### Changed
- **`MCP(...)`: each user now has their own account by default.** `each_user_has_own_account` is `True`, so a key in your `.env` is never used for someone else by accident. If everyone should share one account or one key, set `each_user_has_own_account=False`, also in `MCP.load(...)`. Otherwise say who the agent works for, e.g. `labels=Labels(user="ada")`. On the command line, `nexalware agentos mcp` acts for the user `me`; `--shared` is the one account for everyone.
- **Agents find tools when they need them.** Instead of sending every tool at every step, the engine picks the ones that fit the message, and the model searches for others with `find_tools`. Servers with hundreds of tools now work with every model, and requests are smaller and cheaper. `Agent(find_tools="never")` sends every tool, as before.
- **Very expensive models are never chosen by themselves.** They have their own level, `premium`, and are used only when your code names them. `[models] most_per_million_output_tokens` (25 US dollars by default) sets the limit for the models the engine may choose.
- Approvals are in plain words: what the assistant wants to do, why, the details and a warning when there is one. Apps get them as `action`, `why`, `details`, `warning` and `task` on `ApprovalRequest`.
- Error messages are written for the person using your app: what happened and what to do next. The technical details are in the new `NexalwareError.for_developer` and in the log.
- **Long conversations cost less.** With `memory=True`, when a conversation grows past about 20,000 tokens, old tool results such as web pages are sent to the model short. The engine does it only when it pays: after a break, or when it removes much more than the provider must read again at full price. What people and the agent wrote, and everything since the person's third-latest message, is still sent in full. Nothing is deleted: the model opens an old result again with `read_old_result` when it needs it, without calling the service again. `Agent(shorten_old_results=False)` sends everything every time.
- Only agents with tools that use your computer are told about it (system, folders, programs). Others are told only the date, and no agent is told the minute any more, because text that changes every minute made providers charge the whole conversation at full price again. Give an agent `toolbox.clock` if it needs the time.
- An agent that reaches a limit keeps what it did in its last step, so "continue" carries on from there.

### Added
- **Plans.** For a request with several tasks, the agent makes a plan. The engine keeps the order, runs tasks that do not wait for each other at the same time, and pauses to ask when a task fails or you say no. Events of kind `plan` carry the tasks, so apps can show a checklist. With `memory=True` an unfinished plan survives a restart.
- The strongest model you have a key for takes over when a request has several tasks. Simple messages stay on the everyday model.
- OpenAI's GPT-6 models, through OpenAI's Responses API, with their prices.
- `Agent(can_be_connected={"notion": "pages and notes"})` tells the agent which services a person could connect. When a task needs one, your app gets a `service_can_be_connected` event to show a button.
- `about=` and `always_show_these_tools=` for `MCP` and `Driver`.
- An approval can allow all reading from one service for the rest of the conversation (`ApprovalRequest.reads_from`, `Approval.all_reading`). Tools that change something, spend money or write to people still ask.
- Sign-ins are asked for only when a task needs that service, so one expired sign-in no longer stops other work.
- Each version now has a GitHub release with its wheels and a signed record of how they were built.

### Fixed
- When a provider's account has no credit left, the next provider takes over. Before, the run stopped, because providers answer this as a bad request. The log says which account to top up.
- Speech that holds only clicks and no words is not passed on. Groq's Orpheus voices sometimes returned such sound. The next voice you listed speaks instead, the model is skipped for 10 minutes, and the log says why.
- Long text is never cut in the middle of a letter such as `ọ`, `é` or `字`. Before, a long tool result, approval or search title cut at the wrong place held broken text.
- Finding files with a pattern that has a folder, such as `notes/ọjọ́*.txt`, now works with letters outside English.
- Splitting a very long result that holds broken characters no longer risks running forever.
- A conversation keeps one voice from Python when text to speech is used sentence by sentence, and streamed WAV audio has the right length in its header.
- The engine registers itself once with each MCP sign-in service and every later sign-in, for any user and after restarts, uses that app. Before, it registered again for every sign-in, so an app with a thousand users made a thousand registrations at services like Notion, which may limit or clean them up. The app is kept encrypted in `.nexalware/sign-in-apps/`, like sign-ins, and registered again only when the service no longer knows it.
- Several AgentOS projects on one computer can each take sign-ins. When another program, such as a second engine, has port 47619, the sign-in return page moves to the next free port up to 47628. Apps you registered yourself (`sign_in_app_id`) keep the exact address they were registered with.
- `MCP.check()` and `nexalware agentos mcp check` now say when nobody can sign in to a server yet: its sign-in service does not let apps register themselves and no `sign_in_app_id` is set (as with GitHub, Asana, HubSpot and Box), or the app's keys are missing from `.env`. Before, they said everything was fine until someone tried. `MCP.tools()` raises that problem instead of asking for a sign-in.
- Signing in to an MCP server no longer prints a gRPC line like `I1215 … fork_posix.cc:71] Other threads are currently calling into gRPC, skipping fork() handlers` when the browser opens. It was harmless but looked like a crash. The Python SDK now sets `GRPC_VERBOSITY` to `ERROR` when it is imported, so real gRPC errors are still shown, and a `GRPC_VERBOSITY` you set yourself is kept. Found while testing sign-in against Notion's real MCP server, which worked.
- A key you fill in `.env` while the engine is running now takes effect without a restart, as `.env` changes are meant to. Before, when the engine was started by the `nexalware` command (or the Python SDK, which uses it), every `.env` line, including empty ones like `GROQ_API_KEY=`, reached the engine as if you had set it in your terminal. Terminal variables win over `.env`, so the engine kept the empty value and answered `no configured model` until it was restarted. Now the engine gets only the variables really set in your terminal and reads `.env` itself.

### Security
- Random-input (fuzz) tests run on every change for the parts of the engine that read text from outside: web pages, sign-in headers, addresses, `.env` files, tool results and commands. They found the three text problems above.
- Every GitHub Action the project uses is pinned to an exact commit, so a changed tag cannot alter a release.

## [0.2.1] - 2026-12-12

### Security
- The engine and the Python wheels are built with Go 1.27.5, which fixes two flaws in the standard library's HTTP code that could make it use too much CPU (GO-2026-7051, GO-2026-7052). `golang.org/x/net` is now 0.65.0, which has the same fixes and the HTML fixes GO-2026-6860 and GO-2026-6866. The engine's developer tools use `golang.org/x/crypto` 0.61.0. `nexalware agentos driver new` writes drivers that need Go 1.27.5 too.
- Dependabot groups its updates into one pull request per kind each week and waits 7 days before offering a new release, so broken or malicious releases are usually caught first.

### Fixed
- The release check retries when it cannot reach PyPI, instead of failing on a dropped connection.

### Changed
- AgentOS now leads with what it is built for: "the safe way to run AI agents. Agents ask permission before risky actions, run in a sandbox, and switch to another provider when one fails." The README, `SECURITY.md`, the PyPI page and the package's one-line description say this first.

### Added
- An OpenSSF Scorecard check runs every week and on every change to `main`, and publishes the repository's security score. The README shows it as a badge, and `SECURITY.md` has a new section, "How we check our own security".

## [0.2.0] - 2026-12-08

The first release without a pre-release tag, so PyPI no longer marks it as a pre-release. AgentOS is still 0.x: names and settings may change between minor versions, and the CHANGELOG lists every change.

### Changed
- The README is short: what AgentOS is, a quick start, what you get, safety, examples, the roadmap and how to run the tests, with a CI badge. Everything else moved to the documentation site, [docs.nexalware.com/docs/agentos](https://docs.nexalware.com/docs/agentos), laid out so each SDK gets the same pages: shared pages (how it works, configuration, the command line, the security model, troubleshooting) and, for Python, getting started, the 29 use cases and the guides.
- `SECURITY.md` has a security model, including what a prompt injection can try and what stops it, and what AgentOS cannot stop.
- The README's roadmap says plainly what is not there yet: the TypeScript and Go SDKs, the Windows sandbox, runs that resume after the engine restarts, tracing export (OpenTelemetry) and automatic tests for agent behaviour.
- Documentation links in the READMEs, `SUPPORT.md` and `CONTRIBUTING.md` point to the AgentOS pages on docs.nexalware.com.

## [0.2.0a6] - 2026-12-06

### Changed
- The GitHub repository is now `github.com/nexalware/nexalware-agentos`, the same name as the Python package. Old `github.com/nexalware/agentos` links still open the new address. Links on the PyPI page, in the docs, in the `AGENTOS.md` guide that `init` writes, and in driver projects made by `nexalware agentos driver new` now use the new address.
- The Go module is now `github.com/nexalware/nexalware-agentos/engine` (was `github.com/nexalware/agentos/engine`). Go code that embeds the engine or builds a driver changes its imports to the new path; nothing else changes. The Python package name, `import nexalware_agentos`, the `nexalware` commands and the protocol are the same.
- The package's one-line description on PyPI now says what it is for: building any AI agent, from coding assistants to voice assistants to automations for your apps, with any AI model, on your own machine.

## [0.2.0a5] - 2026-12-05

### Changed
- Agents no longer stop halfway with nothing to show. Models that think before answering (such as Claude Sonnet 5.5) used most of the provider's default reply size of 8,192 tokens on thinking, so a step could end with no answer and no tool call. Agent steps now ask each model for up to 20,000 tokens, within what the catalog says the model can write. A request that sets its own `max_tokens` is unchanged.
- When a reply is cut off by its size before it finished, the model is told to carry on from where it stopped, in smaller steps, up to 3 times, instead of the task ending.
- In a conversation, an answer that was not streamed, such as the note of a task that stopped early, is now shown. Before, the screen showed only the footer, so it looked as if the agent was thinking without answering.
- The conversation's spinner shows how long the agent has been working after 5 seconds, so a long think no longer looks frozen.
- A failed agent run writes its error to the engine log, not just "error".
- Big tasks are shared out. The instructions of an agent that leads crew agents now say: for a big task, such as building a project, first tell the person the plan in a few lines, give independent parts to crew agents (each with its own files, never the same file to two of them), join them up and check the result works. It reports after each part what is done and what is next, and stops to ask only for a decision only the person can make or something risky or surprising.
- In a terminal conversation (`agent.run()` with no message), a task has no step limit and may work for up to two hours, unless the developer set `max_steps` or `timeout`. The person can stop it any time with Ctrl+C. Elsewhere the limits are unchanged. `max_steps` may now be up to 1000 (was 100).

## [0.2.0a4] - 2026-12-05

### Added
- In a conversation, **Shift+Enter** starts a new line and **Enter** sends. Option+Enter (Mac), Alt+Enter and a `\` before Enter also start a new line in every terminal. Pasted text arrives as one message instead of one message per line, and the up arrow brings back earlier messages. The SDK now depends on `prompt_toolkit` for this.
- `/terminal-setup` in a conversation makes Shift+Enter work in the VS Code, Cursor and Windsurf terminals, which send the same key for Shift+Enter as for Enter. It shows the one keyboard shortcut it adds and asks first; a shortcuts file with comments is never rewritten, and the person is shown what to paste instead.

- Screen recordings run in the background: `record_screen` returns at once so the agent and the person carry on, records up to an hour, and stops by itself or when the person says stop, with the new `stop_recording` tool, even in a later message. Later tasks are told which recordings are going on or have finished and where each video is.
- After every answer to an approval question, one line says what was allowed or declined and that the agent is carrying on, and the conversation's spinner comes back. When the person answered a macOS window and macOS said yes, they are thanked and told the agent is carrying on.

### Changed
- Approvals, at the owner's request: after the agent reads the web, what was allowed before keeps counting, except letting commands use the internet, which asks once more unless it was allowed "always". An "always" answer always counts. When a task has a thread (such as the terminal conversation), "yes for the rest" lasts the whole conversation: until the person leaves or starts a new one.
- Long tool calls no longer time out: a provider's reply counts as started on its first message, not its first text, so a model writing a whole file is no longer cut off after 30 seconds.
- A reply that reaches its size limit while writing a tool call no longer runs that half-written call; the model is told to write big files in parts.
- A task that stops early (a timeout, a limit, Ctrl+C) keeps the person's message and the steps taken in the conversation's memory, with why it stopped, and the terminal says to type "carry on". Before, the agent forgot the task entirely.
- When macOS keeps the Desktop, Documents or Downloads folder or iCloud Drive private, the agent no longer gets a vague "not allowed" and guesses at a reason. The engine checks that macOS is the one refusing, opens System Settings at Files and Folders, tells the person which switch to turn on for their terminal app, and tells the model to explain this instead of trying again. The computer description given to the model names these folders too.
- An approval question writes a long command once. Before, a command that also used the internet or came after reading the web was written in full in every reason, then again underneath. In the terminal, the question's first line shows the command's first line, with the whole command underneath.
- "Ran …" lines show the command's first line and how many lines follow, instead of a whole script. In a conversation, commands and changed files appear as quiet steps under the agent's name, with at most 20 lines of each change.

## [0.2.0a3] - 2026-12-04

### Added
- `agent.run()` with no message opens a conversation in the terminal, like a chat: the person types, the agent answers and remembers, until `/exit`. `agent.run("task", keep_talking=True)` starts with a task and then keeps talking. Answers are drawn as formatted text (headings, lists, tables, coloured code), steps show as they happen, and each answer ends with its model, steps and cost. Ctrl+C stops an answer; `/new`, `/cost`, `/help` and `/exit` are built in. With no approver, questions are asked in the terminal. The conversation is forgotten on leaving unless the agent has `memory=True`. With no person at a terminal it raises an error at once instead of waiting.
- `Agent(title=...)` names the conversation screen; "Nexalware AgentOS" by default.
- The SDK now depends on `rich` for the conversation screen.
- A "Use cases, with complete code" section in the README and on PyPI (also `docs/use-cases.md`): 29 complete programs, from a script to a web app, a phone app, a desktop app, Telegram, Slack, Discord, WhatsApp, voice, scheduled jobs and a remote engine. Every example in the README now shows all its imports and definitions, so it runs as written.

### Changed
- **Helpers are now called crew agents**, everywhere: `Agent(crew_agents=4)`, `reply.crew_agents` with `CrewAgentSummary` items, progress events `crew_agent_started`, `crew_agent_finished`, `crew_agent_failed` and `crew_agent_cancelled`, messages such as "Started a crew agent: Nigeria", `[agents] crew_agents` and the model feature `crew_agents` in `nexalware.toml`, `nexalware agentos run -crew-agents n`, and the tools the leading model uses (`start_crew_agent`, `list_crew_agents`, `cancel_crew_agent`). The old names `Agent(helpers=...)`, `[agents] helpers`, `features = ["helpers"]` and `-helpers` still work for now; `Agent(helpers=...)` warns. The protocol keeps its field numbers, so older SDKs still talk to the new engine.
- When a provider says a request is too large for it (HTTP 413, such as Groq's free-tier tokens-per-minute cap), the engine now moves on to the next model instead of ending the run. The engine log also records the provider's own reason (one short line, never sent to callers) whenever a provider refuses a call.
- `ask_in_terminal` is easier to read. Each question sits in a frame headed with what kind of action it is ("Changes files", "Runs a command"); actions that are hard to undo (deleting, moving, installing, spending money) are headed "CAREFUL" in red. Each argument gets its own labelled line. File changes show removed text as red `-` lines and new text as green `+` lines; commands show one step per line (split at `&&`, `||`, `;` and `|` outside quotes), long lines wrap at spaces without losing a character, and the heading names the programs the command runs. Long contents show their line count and the first 12 lines (40 in all); `v` opens every line in a scrolling viewer (`q` closes it). The `+`, `-` and `$` marks stay without colour, which is used only on a real terminal and never with `NO_COLOR`. Control, hidden and text-reversing characters in the arguments are shown as visible codes, so a call cannot rewrite or hide part of the question.

## [0.2.0a2] - 2026-12-04

Everything since the first open-source release; 0.2.0a1 was an early preview of agents.

### Security
- A sign-in is refused when the browser comes back with an `iss` that is not the sign-in service's own address, or without one when the service says it always sends it (RFC 9207). This stops a sign-in being swapped for one from another service.
- Once an agent of a run has read the web, changes and commands in the starting folder ask first, since a page can hide instructions. So does everything allowed before the web was read: "always" answers from earlier tasks and "yes for this task" answers, for changing and deleting files, commands and their use of the internet. A yes given after the web was read covers the rest of the task; such a question cannot be answered "always".
- A run whose time ran out while it waited for a tool now always ends as out of time. Before, it could sometimes take one more step and end as completed.
- Errors about a tool's arguments no longer show the engine's folder, which could hold the person's account name.
- A no from the approver is remembered for the whole run, helpers and agents used as tools included: the same call is refused without asking again, and the model is told to stop and tell the user. `Approval(False, for_run=True)` refuses the whole tool for the run. Calls are compared with their arguments in a canonical form, so spacing or key order cannot get around a no or the repeat check.
- The engine and the Python wheels are built with Go 1.27.4, which fixes known flaws in the standard library's HTTP, HTTP/2 and certificate code that Go 1.27.1 had (GO-2026-6859, GO-2026-6809, GO-2026-6617 and others). `nexalware agentos driver new` writes drivers that need Go 1.27.4 too.

### Added
- Tool drivers (ADR 0008 T4): tools written in any language, run by the engine and used by agents from every SDK. Add one to `nexalware.toml` with `kind = "tool"` and give it to an agent with `Agent(tools=[Driver("weather")])`; choose tools with `use_only_these_tools` and `never_use_these_tools`, and make more ask with `ask_before_using`. Each tool says what it touches and whether it changes something, so the owner's rules and the action log apply. The Go driver kit gains `driverkit.MainTools`, `ToolDriver` and `driverkit.Failed`; `nexalware agentos driver new <name> -kind tool` creates a working project and `driver test -kind tool` checks it. Driver protocol: `KIND_TOOL` and `ToolDriverService`; SDK protocol: `ToolSpec.driver`.
- `MCP(sign_in_permissions=[...])` asks people to allow only what the agent needs, e.g. `["repo"]` for GitHub or `["channels:read", "chat:write"]` for Slack. `nexalware agentos mcp sign-in --url ... --name github --app-id GITHUB_APP_ID --app-secret GITHUB_APP_SECRET --permission repo` does the same from the terminal.
- Sign-ins work with services that name their whole site as the resource, as Slack's does, and accept Slack's "user" tokens.
- MCP servers in the engine (ADR 0010, step 1): an agent's `ToolSpec.mcp` names a program on this computer (`start_command`) or a server on the internet (`url`), and its tools reach the model as `<server>__<tool>`. Keys come from `.env` through `secrets` or `headers`, or per user through `StartRun.user_secrets`; `use_only_these_tools`, `never_use_these_tools` and `run_without_asking` choose what is offered and what asks. Every MCP call asks first by default and is logged with the new effect `EFFECT_MCP`. Nothing is downloaded by itself: `npx`, `uvx` and `docker` are started so they never download, and what is missing is explained with steps. In Python: `MCP(name, start_command=... | url=..., ...)` in `Agent(tools=[...])`, `MCP.load("mcp.json")`, and `.check()`, `.tools()`, `.call()` and `.for_user()` to look at a server and call its tools from code with no agent (engine calls `InspectMcpServer` and `CallMcpTool`).
- `nexalware agentos mcp tools|check|install`: see every tool of an MCP server and whether agents get it and whether it asks, check every server in `mcp.json` with steps for each problem, and download a server after saying what will be downloaded and asking.
- Signing in to MCP servers with an account (OAuth), so nobody copies tokens: the first time an agent uses a server that needs it, the person gets a link (`Agent(ask_to_sign_in=...)`, by default printed and opened in the browser), signs in, and the run carries on. Sign-ins are kept encrypted with `NEXALWARE_SECRETS_KEY` (added to `.env` by `nexalware agentos init`), renewed by themselves, and kept per user with `each_user_has_own_account=True`. `MCP.sign_in()`, `MCP.sign_out()`, `sign_ins()`, `finish_sign_in()` for apps on a server, and `nexalware agentos mcp sign-in|sign-ins|sign-out`.
- `Agent(start_in_folder=...)`: the folder the agent starts in, when it is not the program's own. `agent.run(..., user_secrets={...})` passes one user's keys for MCP servers, kept in memory for that run only.
- A commands test in `nexalware agentos models check`: right after the tools task, each new model gets a short task on a pretend computer where the first obvious command fails, and models that read the error and try another way get `features = ["tools", "commands"]`. Claude Opus 5.5, Fable 5.2, Sonnet 5.5, Haiku 5.5 and gpt-oss-120b passed it 3 times in a row and are marked in the built-in catalog.
- An agent that can run commands (`toolbox.computer` or `toolbox.terminal`) with a model that has not passed the commands test gets one plain warning at the start of the run (`RunStarted.advice`); the run goes ahead. Requests that offer `run_command` try the models that passed first, cheapest first within a quality level.
- `nexalware agentos init` also writes `AGENTOS.md`, a step-by-step guide beside `.env` and `nexalware.toml`: what each file is, keys, models, a first program, agents, the toolbox, approvals, memory, permissions, engine commands and fixes for common problems. Like the other files, it is never overwritten.
- `toolbox.web_search`: free web search with the model's own search when one of the run's models has it (Claude's, priced per search and added to the run's cost), or SearXNG on this computer. `nexalware agentos searxng install|start|stop|status|remove` runs SearXNG in Docker, on this computer only; nothing is downloaded until asked.
- `toolbox.web_fetch` keeps headings, code, lists, tables and links as Markdown, reads PDFs (with `pdftotext`), and returns long pages in parts. `toolbox.read_site` reads up to 30 pages of one part of a site, following `robots.txt`.
- `toolbox.computer(never_use_these_tools=[...])` gives every part but those named.
- `toolbox.mouse_and_keyboard`: `click` (on a point of the last screenshot), `type_text` and `press_keys`, each asking every time; part of `toolbox.computer`. macOS and Windows need nothing extra; Linux uses `xdotool` on X11 and `wtype` or `ydotool` on Wayland.
- `toolbox.record_screen`: a video of the screen saved to a file, asking every time; part of `toolbox.computer`.
- The person sees each change as it happens: every file made, edited (with the changed lines), moved or deleted, and every command run (`PROGRESS_KIND_FILE_CHANGED`, `PROGRESS_KIND_COMMAND_RAN`; `Notice(kind="file_changed" | "command_ran")`, printed by `tell_in_terminal`).
- `install_program`: installs the helper programs the tools need, after asking; on Linux the system asks for the password in its own window. When it cannot, the person gets numbered steps, and the agent checks again when they say they are done.
- Sandboxes on every system. Linux: bubblewrap, which the agent offers to install (and allows on Ubuntu 24.04 and later), switching on with no restart. Windows: an AppContainer, which does not work yet (PowerShell inside it cannot load its commands); until it does, every command on Windows asks first. Where none works, every command asks, as before. The engine checks the Windows sandbox in the background, so starting never waits for it.
- Screenshots, recordings and clicks check first that the screen is not locked or asleep and, on macOS, that screen recording is allowed. A no from macOS opens System Settings at the right place and tells the person what to turn on.
- Plain step-by-step help when web search is not set up, and when Docker is missing or not running for `searxng install`.
- Administrator prompts on every system (`sudo`, `doas`, `pkexec`, `runas`, `gsudo`, `Start-Process -Verb RunAs`) are refused with the command shown, and "requires elevation" errors get a plain note. Computers with no screen are recognised: screenshots and clicks are refused with a note.
- CI runs on Linux, macOS and Windows.
- Agents that use the computer ([ADR 0009](docs/adr/0009-agents-that-use-the-computer.md)). Every agent is told which computer it runs on: system, chip, shell, time zone, starting folder, programs and installers found, free disk. The home folder is always written as `~`.
- `toolbox.computer`: the terminal, files, web pages and the clock in one line. `toolbox.terminal` runs commands in the computer's own shell, with background commands for servers and long builds. `toolbox.files` reads, finds, searches, writes, edits, changes many files at once (all or nothing), copies, moves and deletes. No folders or commands are set in code: an agent starts in the folder the program runs in (`StartRun.folder`) and works there freely; deleting, changing other folders, the internet from commands, installing and secrets ask first (`ApprovalRequired.asks` says what, in plain words). A yes for the rest of the task covers the same kind of action in the same folder. Deleted files go to `.nexalware/trash`. On macOS commands run in a sandbox that enforces these rules.
- `ask_in_terminal`, a ready-made approver: it says what the agent wants to do and the exact call, and offers yes once, yes for the rest of the task, no, and no for the rest of the task; Enter or no terminal is no.
- `web_fetch` (public pages only, private addresses refused at connect time and on every redirect) and `clock` built-ins.
- `agents_can_only_use` in `[tools.permissions]`: folders agents can never leave, even with a yes. Paths, commands' folders and `write_folders` outside them are refused, and on macOS commands cannot read the rest of the home folder.
- Agents and their helpers never change the same file at the same time: each file change waits for the one before it, and a command waits until no other command or file change of the task is under way. Background commands (`start_command`) are not part of this.
- `can_only_use` for `toolbox.computer`, `toolbox.terminal` and `toolbox.files`: the only folders the agent may use, e.g. `toolbox.computer(can_only_use=["~/projects"])`. Left out, it is the home folder and the folder the program runs in. Every list of the run applies, the owner's `agents_can_only_use` included, so the strictest wins. The agent is told its folders.
- `toolbox.screenshot` (asks every time; the picture is shown to the model, or the agent is told its model cannot see pictures), `toolbox.clipboard` (read and write; both ask first, under the new owner category `clipboard`), `toolbox.open` (a file, link or macOS app, asking first; never programs or scripts) and `toolbox.notify` (a desktop notification, at most 20 a task). All four are part of `toolbox.computer`.
- `Agent(notifier=...)`: what the person should know while the agent works, such as a macOS window waiting for their answer, reaches them wherever they are. It gets a `Notice`; the default `tell_in_terminal` prints it, your own function can send it to a web page or chat app, and `None` says nothing.
- Questions from the operating system (macOS): the engine spots commands that make macOS ask the person, such as AppleScript controlling an app, keystrokes or screen capture. It never answers these windows. If such a command is still waiting after 3 seconds, the person is told which window to answer (`PROGRESS_KIND_SYSTEM_ASKING`, passed to the agent's notifier, and with `events=True` also a `system_asking` event). If macOS says no, the agent is told where to change it in System Settings, and the same request is refused for the rest of the task, since macOS asks only once.
- Installs are asked about in plain words, e.g. "install ffmpeg with Homebrew", and the agent is told to put Python packages in the project's virtual environment and never to use sudo.
- "Always" answers: `Approval(always=True)` (`ApprovalDecision.always`) allows changing or deleting files in a folder, the internet for commands, or one program's commands for that agent in every later task on this computer, where `ApprovalRequired.can_approve_always` allows it. Never for keys, system folders, installs, money, repeats or tools that ask every time. They are kept in `.nexalware/approvals.json`, which agents cannot change; `nexalware agentos approvals list` shows them and `approvals forget <number>|all` takes them back. `ask_in_terminal` offers it when allowed, typed in full as `always`.
- `[tools.permissions]` in `nexalware.toml`: the owner's last word over every tool. `never` refuses tools that touch what it lists before a run starts; `ask_first` (default screen, money and messages) makes them ask the approver first. A developer tool with the `messages` effect now asks first by default.
- Engine kernel with hot-reloaded settings from `.env` and `nexalware.toml`.
- Models module: OpenAI, Anthropic, Groq, Ollama and any OpenAI-compatible endpoint, quality tiers, automatic fallback, circuit breakers, rate-limit pauses, streaming and images.
- Voice: speech to text and text to speech, with fallback that keeps the same voice.
- `nexalware` command-line tool: `init`, `engine`, `chat`, `models`, `transcribe`, `speak`, `ollama` and `conformance`.
- Python SDK `nexalware-agentos` 0.1.0a1.
- SDK conformance suite that runs offline against fake providers.
- Model drivers: separate programs declared in `[drivers.<name>]` that add models to routing. The engine starts each in a clean environment with only its listed secrets, checks its health, restarts it after a crash, and skips its models while it is down. The driver protocol is `nexalware.agentos.driver.v1`.
- `Status` reports each driver's state, version and restarts; `nexalware agentos engine status` shows them.
- Go driver kit `driverkit`: a model driver is one type with `Models` and `Complete`; the kit does the handshake, health, serving, shutdown and error mapping.
- `nexalware agentos driver new` creates a working driver project; `nexalware agentos driver test` starts a driver as the engine would and checks it against the driver protocol.
- Public Go package `github.com/nexalware/nexalware-agentos/engine`: embed the engine with `engine.New`, `Run`, `WaitReady` and an in-process `Client`. `nexalware-engine` and the conformance suite now use it.
- Driver models without a tier are listed by `ListModels`.
- Voice fallback across providers: `SpeakRequest.voices` lists voices in order of preference, and each model uses the first it offers. The catalog adds OpenAI's `gpt-4o-mini-tts`, `tts-1` and `whisper-1`.
- Rate-limit errors carry a `RetryInfo` detail and say how long to wait, also when every model was skipped while paused.
- `SpeakRequest.choices`: voices in order of preference, each optionally pinned to one model. Preferences are tried in the caller's order.
- `nexalware agentos voices` lists every voice; `speak -voice a,b` takes several.
- Named voices in `[models.voices.<name>]` of `nexalware.toml`, used by name from code and listed by `ListModels.named_voices`.
- A conversation (`labels.thread`) that had to switch voice keeps the new voice until it has been idle for an hour; the engine logs each switch.
- `RunAgent` protocol for agents: tools, approvals, helpers, progress and results.
- Tool calling in every provider adapter (OpenAI, Groq, Ollama and OpenAI-compatible servers, Anthropic), streamed or not, with live tests (`make live`).
- Agents module: `RunAgent` runs a model that calls tools in a loop, with argument checks against each tool's JSON Schema, parallel tool calls, step, time, cost and per-tool limits, fallback to another model mid-run, and runs that never slow each other down (`[agents] max_runs`).
- Messages during a run: `AddMessage` joins a new user message before the agent's next step, or at once with `interrupt`.
- Python SDK agents: `Agent` with `run`, `stream`, `arun` and `astream`; plain functions as tools with their schema read from type hints and docstrings; parallel tools; `send` to add a message while the agent works; `cancel`; `events=True` for every step.
- `nexalware/agent` alias, the default model of agents: models proven at leading helpers first, then any that call tools. When an agent's model cannot lead helpers, the run's first event carries plain-words advice, shown to the developer once as an `AgentAdvice` warning; `helpers=0` hides it.
- Memory module: agents with `memory` keep each thread's history in the owner's store (`[memory]`: SQLite by default, Postgres, or none), trimmed by whole turns to fit the model, at most `max_messages_per_thread` per thread, images left out. `ForgetThread` deletes a thread. Python: `Agent(memory=True)`, `thread=` on runs, `agent.forget(thread)`.
- Sensitive actions: tools with effects or approval are written to a permanent action log (`[actions]`: SQLite by default, or Postgres) before they run, and every step after. Approvals are locked to the exact arguments and used once; the engine enforces `max_amount` and `max_total`, flags repeats, runs sensitive calls one at a time, and records results that never arrive as `unknown`. `ListActions`, `GetAction` and `ResolveAction` review and settle them.
- Agents as tools: a tool can be another agent (`ToolSpec.agent`), run by the engine in the same stream with a fresh context, its parent's time and cost budget, its parent's approver, and at most 3 levels of nesting. `ToolCallRequested.agent` and `ApprovalRequired.agent` name the agent that asked. Python: `agent.as_tool(description)` and `AgentTool`; the warning about a missing approver now appears at the first run and covers the whole team.
- Helpers: an agent whose model passed the live tests for leading helpers splits big tasks among helpers that run at the same time, with the built-in tools `start_helper`, `next_result`, `list_helpers` and `cancel_helper`. Helpers start fresh, get only the agent's tools and its model or a cheaper tier, share its time, budget, approver and `max_total`, never start helpers of their own, and are stopped when the agent ends. Progress events name each helper's part; `RunCompleted.helpers` summarises them. `[agents] helpers` caps or turns them off for every agent. Tool names `start_helper`, `next_result`, `list_helpers` and `cancel_helper` are reserved.
- Catalog: Claude Opus 5.5, Fable 5.2, Sonnet 5.5, Haiku 5.5 and gpt-oss-120b passed the live tests for leading helpers (`features = ["tools", "helpers"]`).
- Python SDK helpers: `AgentReply.helpers` with `HelperSummary`, and `task` and `run_id` on progress events.
- `nexalware agentos models check`: asks every configured provider, and Ollama, which chat models it offers now; shows the model each quality level uses; then, one question at a time with the arrow keys, adds new models after a short practice task that checks they use tools, and stops using models a provider removed. Choices are appended to `nexalware.toml` and never change what is already there; without a terminal it only reports, and `--yes` takes the defaults. `init` points to it.
- `nexalware agentos init` is a guided screen in the same style: the Nexalware AgentOS banner on the first run, one line per step in plain words (what was created, kept or protected, and the engine starting with the providers it found), what you can build, and numbered next steps with a first program in your project's language. Plain text without a terminal or with `NO_COLOR`.
- When a provider says it no longer offers a model, the engine skips that model for 15 minutes instead of calling it on every request, falls back to the next model, and logs one warning that says to run `nexalware agentos models check`. The caller's error says the same. Other models of the provider are unaffected, a model downloaded through Ollama is tried again at once, and the list of skipped models has a fixed size.
- One log line per agent run, for the owner: outcome (with a stable reason code when it failed), steps, tool calls per tool, model, duration, tokens and cost. Agents used as tools and helpers log their own line, and the main run's line holds the whole tree of runs under it with each one's model, outcome, time and cost. Message content and tool arguments are never logged.
- `nexalware agentos run "task"`: try an agent from the terminal. It shows the model, each helper as it starts and finishes, the answer, and the time, steps, tool calls, helpers and cost; Ctrl-C stops the run.
- `nexalware.toml` takes `[[models.chat]]` entries, which join the built-in catalog (replacing a built-in entry of the same model), and `[[models.unavailable]]` entries, which are never used. Ollama models report their tools, images and context size.
- A shared look for the command line: a NEXALWARE AGENTOS banner in the brand colours, steps along a guide line, spinners, and questions answered with the arrow keys; plain text without a terminal or with `NO_COLOR`.
- `nexalware agentos actions list|show|resolve` to review sensitive tool calls and record what really happened.
- Python SDK approvals: `tool(approval=True, effects=[...], amount=..., max_amount=..., max_total=...)`, usable as `@tool(...)`; `Agent(approver=..., approval_timeout=...)` with `ApprovalRequest` and `Approval`; an `approval` event; `ToolContext.action_id`. A tool call runs at most once, and a sensitive tool's result that arrives after the run's connection closed is recorded in the action log. `nexalware_agentos.actions` lists, gets and resolves actions.
- Catalog `features` (`tools`, proven by live tests) and `price` per model, including Anthropic's cache prices and Haiku's long-prompt prices.
- Python SDK 0.2.0a1: agents (`Agent`, tools from functions, memory, approvals, agents as tools, helpers), plus `audio.list_voices()`, `audio.named_voices()`, `audio.preview()`, `Voice`, `Speech.play()`, and an automatic restart of an engine left running from an older release.
- Python SDK 0.1.0a3: `audio.speak(voice=[...])` and `NexalwareError.retry_after`.
- Python SDK 0.1.0a2: images in messages (`Message(..., images=[...])`, any number), usage `Labels` on chat, stream, transcribe and speak, `served_model` on replies and streams, and `status()` for the engine's providers, modules and drivers.

### Changed
- `nexalware.toml` written by `init` is reorganised for beginners: how to change a setting in three steps, the sections people change most first (what agents may do, MCP servers, models, memory, agents), advanced ones last. It now lists `ask_first`, `[tools.mcp]` and `[agents] helpers`.
- Plainer setting names: `longest_reply_seconds` (was `stream_max_seconds`), `skip_provider_after_failures` (`circuit_failure_threshold`), `skip_provider_for_seconds` (`circuit_open_seconds`), `download_missing_ollama_models` (`ollama_auto_pull`), `most_agents_at_once` (`max_runs`) and `database_address_in_env` (`url_env`). The old names keep working; the engine log names the new one, and a file that sets both is refused.
- `toolbox.computer(leave_out=...)` is now `toolbox.computer(never_use_these_tools=...)`, the same name MCP servers use.

### Documentation
- New example, [Alisa, the agent](examples/voice-assistant-agent): the voice assistant rebuilt as an agent with web search, the clock, screenshots, reminders as a Python tool, memory and approvals by voice or typing. The first Alisa stays as it was.
- The README covers everything built so far: use cases, guides for models, voice, agents, teams, approvals, the toolbox and MCP servers, configuration, safety, a command-line reference and troubleshooting, with links to the website (nexalware.com/agentos) and the documentation (docs.nexalware.com).
- CONTRIBUTING, SECURITY and the Code of Conduct are written out in full, and a new SUPPORT.md says where to get help. The issue form links the documentation and SUPPORT.md.
- The SDK and engine READMEs no longer say only the models module exists, and `nexalware help` lists `run` and `mcp`.
