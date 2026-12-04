# ADR 0009: Agents that use the computer

**Status:** Accepted; steps 1 to 4 built
**Date:** 2026-12-04
**Replaces:** phase T2 of [ADR 0008](0008-built-in-tools-and-permissions.md), and its `[tools.files]` folder list

## In plain words

An agent should be able to do real work on the computer it runs on, the way a coding assistant does: run programs, write and run scripts, change code across many files, install what it needs, edit videos and images with the computer's own programs, open apps, search the web and read documentation.

The developer writes no commands, no folder lists and no settings:

```python
agent = Agent(
    instructions="You help me with my computer.",
    tools=[toolbox.computer],
    approver=ask_in_terminal,
)
agent.run("Cut the first 30 seconds of every video in ~/Videos/trip into a new folder")
```

The person stays in control. The agent works freely in the folder the program runs in. Deleting, going to another folder, using the network from a command and installing anything ask first, with answers like *yes*, *yes for this task*, *always* or *no*.

## Context

ADR 0008 planned `run_command` as a program-and-arguments tool with folder lists in `nexalware.toml`. Talking it through showed three problems:
- Developers, especially beginners, do not know which commands to allow. Nobody sets command lists for a coding assistant either: it writes its own commands from what its model learned, and the person approves.
- `nexalware.toml` is hard to read. Permissions belong next to the tools in code, and mostly in the person's own answers.
- A program-without-shell tool is too weak: pipes, scripts and installs are what make an agent capable.

What makes a coding assistant capable is small: it is told what computer it is on, it has a shell tool and tools for files and the web, and every action passes a permission check. The model already knows the commands.

## Decision

### 1. Every agent knows its computer

At the start of every run, the engine tells the model, whatever tools the agent has:
- the operating system and version, the chip and the shell
- the time zone and today's date
- the folder the program runs in, the agent's starting folder
- the programs it found (`git`, `python3`, `node`, `go`, `ffmpeg`, `docker`…) and the installers it found (Homebrew, apt, winget, pip, npm)
- free disk space

It is part of the engine, not a tool, so it cannot be forgotten. Because it goes to the model provider, the home folder is always written as `~`, so the person's account name is never sent. The SDK sends the program's folder with each run.

### 2. The toolbox

| Tool | What it gives the agent |
|---|---|
| `toolbox.computer` | **Everything below in one line.** The usual choice: it gives the agent the computer |
| `toolbox.terminal` | The shell alone: `run_command` in the computer's real shell (zsh or bash, PowerShell on Windows), and background commands (start, read output, stop) for servers and long builds |
| `toolbox.files` | The file tools alone, for agents that should not run commands |
| `toolbox.web_search` | Free web search (section 7) |
| `toolbox.web_fetch` | Reads a page or PDF, keeping headings, code and links; long pages in parts |
| `toolbox.read_site` | Reads a documentation site from a starting page, on that site only, up to a page limit |
| `toolbox.screenshot` | A picture of the screen; always asks |
| `toolbox.clipboard` | Reads or sets the clipboard; asks |
| `toolbox.open` | Opens a file, app or link in its usual app; asks |
| `toolbox.notify` | A desktop notification |
| `toolbox.clock` | Already built |
| `toolbox.record_screen` | A video of the screen saved to a file; asks every time |
| `toolbox.mouse_and_keyboard` | Click, type and press keys; asks every time |

`toolbox.computer(leave_out=["clipboard", "screenshot"])` gives every part but those. The parts are `terminal`, `files`, `screenshot`, `record_screen`, `clipboard`, `open`, `notify`, `mouse_and_keyboard`, `web_fetch`, `web_search`, `read_site` and `clock`.

**File tools:** read a file or some of its lines, read many files at once, list a folder as a tree, find files by pattern, search inside files, write, edit, change several files in one step (all or nothing), make a folder, move, delete. Deleted files go to a trash folder in `.nexalware/trash`, never straight away.

Mouse and keyboard control (section 10) is part of `toolbox.computer`, since every click and key press asks the person.

### 3. Where the agent may work

- **Its starting folder** (where the program runs): reading, writing and running commands need no approval.
- **Anywhere else:** the first time, the engine asks: *"The agent wants to change files in ~/Videos. Allow?"* The person tells the agent about other folders in the chat. No folder is set in code.
- **Deleting** asks, inside the starting folder too. This covers the delete tool and commands that are plainly deletes (`rm`, `rmdir`, `del`, `Remove-Item`, `git clean`, `find … -delete`). Builds and tools that tidy their own temporary files are not stopped; that is a known limit.
- **Network from a command and installing** ask (section 5).
- **Always ask:** secret files (`.env`, `~/.ssh`, keys, password stores) and system folders, even inside an approved folder.

**How it is enforced.** On macOS and Linux, each command runs inside the operating system's sandbox. The sandbox lets it change only its approved folders and gives it no network. The model can say a command needs more (another folder, the network). The engine asks the person for exactly that, and the sandbox grants only that. If a command is blocked, the model is told why and how to ask. On Windows, which has no comparable sandbox, every command asks unless the person chose *always* for it. Where no sandbox is available on Linux, it behaves like Windows.

The environment a command sees holds no keys from `.env`.

### 4. Approvals

| Answer | Covers |
|---|---|
| **yes** | This one action |
| **yes for this task** | The same kind of action, in the same place, for the rest of this run |
| **always** | The same kind of action in that folder and the folders inside it, for this agent, in future runs too |
| **no** | Declined, and remembered for the run (already built) |

- *Always* is per folder and per kind of action. A new folder asks again once. There is no "always, everywhere".
- For commands outside the sandbox (Windows), *always* covers that program, e.g. `git`, never every command.
- *Always* answers are kept in the engine's folder (see "As built (step 2)"). `nexalware agentos approvals list` shows them and `nexalware agentos approvals forget` takes one back.
- Developers can still change what asks, per tool, in plain words: `toolbox.computer(ask="everything")`, or `ask="nothing"` for throwaway machines. A beginner never needs these.

### 5. Installing what is missing

The agent sees what is missing from the computer information or from a "command not found" error. It installs it the usual way for that computer: `brew install ffmpeg`, `pip install` inside the project's environment, `npm install`, `winget install`.

- Every install asks, in plain words: *"The agent wants to install ffmpeg with Homebrew. Allow?"* On yes it installs and carries on; on no it stops and says what it could not do. Nothing downloads on its own.
- Installs that need an administrator password (`sudo apt install`) are never run by the engine. It shows the exact command for the person to run, and the agent continues when they have.

### 6. Questions from the operating system

Some actions make the operating system ask the person itself, e.g. *"Terminal wants to control Safari"*, or access to the screen, camera or contacts. The engine never answers these windows; they protect the person from programs like it.
- While the window waits, the engine tells the person: *"macOS is asking whether to let Terminal control Safari. Please answer the macOS window."* It names the app that started the engine, which is the name macOS shows.
- **Allowed:** the command finishes and the agent carries on.
- **Denied:** the engine recognises the error, stops the agent from trying again in this task, and explains how to change it later, e.g. *System Settings → Privacy & Security → Automation*, because macOS asks only once.
- Password prompts (`sudo`, Windows administrator approval) and computers with no screen are reported the same way.

### 7. Free web search

AgentOS does not pay for or require a search service:
1. **The model's own search**, when the developer's model provider offers it with the model.
2. **SearXNG on the person's computer**, free and private, installed only when they run `nexalware agentos searxng install`. It can be blocked by search engines at times, and the error says so.
3. **Anything else** a developer adds with `@tool` or a tool driver.

Web pages and search results reach the model marked as content from the web, not instructions. After a run has read the web, its next command that changes something asks, even where it would not have.

### 8. Choosing a model that can do this

- `nexalware agentos models check` adds a short commands test, so the engine knows which models use the terminal well.
- If the developer names a model that failed it for an agent with `toolbox.computer` or `toolbox.terminal`, they see one plain warning at the start, e.g. *"qwen3:8b often makes mistakes with commands. nexalware/agent is more reliable."* The run goes ahead: it is their choice.
- With a `nexalware/…` name, the engine picks the cheapest model that passed the commands test.

### 9. `nexalware.toml`

Permissions no longer need it: every setting is an argument in code first. It keeps two optional lines for the person who runs the engine, as a last safety stop: `never = ["commands"]` and the like, and `agents_can_only_use = ["~/projects"]`, folders agents can never leave even with a yes. The generated file is shortened to the settings people actually change. `ask_first` is still read; `[tools.files]` was dropped before release.

### 10. Mouse and keyboard

`toolbox.mouse_and_keyboard` adds three tools, each asking the person every time (`Touches: screen`):
- `click(x, y, button, clicks)`: a point of the **last screenshot**, in its pixels. The engine keeps the screenshot's size and turns the point into a fraction of the screen, so it lands right on Retina and scaled displays. No screenshot yet, or a point outside it, is refused.
- `type_text(text)`: types up to 2,000 characters where the cursor is.
- `press_keys(keys)`: one key or shortcut from a fixed list (`enter`, `tab`, `escape`, arrows, `pagedown`, `f1`–`f12`, letters and digits, with `cmd`, `ctrl`, `alt`, `shift`). Anything else is refused, so no text can slip through as keys.

Each system uses its own programs, nothing to install on macOS or Windows: CoreGraphics events and System Events through `osascript` on macOS (the Accessibility question is asked once, and a no is handled as in section 6), `user32` and `SendKeys` through PowerShell on Windows, `xdotool` on Linux with X11. On Wayland, `wtype` types and presses keys where the desktop allows it (Sway and similar), and `ydotool` does everything else on any Wayland desktop, GNOME and KDE included: version 1 through its helper `ydotoold`, the older 0.1 (Ubuntu 24.04) through `/dev/uinput`. `install_program` installs them and, with the person's password in the system's own window, starts the helper or opens `/dev/uinput` to the person until the computer restarts. Clicks on Wayland are placed from the screenshot's full size, so they can be off on scaled displays; the model checks with a screenshot. The model is told to take a screenshot after acting, and never to type passwords.

## Phases

| Step | What |
|---|---|
| 1 | Computer information, `toolbox.computer`, `toolbox.terminal` and the file tools with move, delete, trash and multi-file changes, the folder rule and the sandbox |
| 2 | The new approval answers and saved *always* approvals (built) |
| 3 | Questions from the operating system, installs and administrator prompts (built for macOS) |
| 4 | `screenshot`, `clipboard`, `open`, `notify` (built) |
| 5 | `web_search`, the new `web_fetch`, `read_site`, `leave_out` (renamed `never_use_these_tools` in ADR 0010 step 5), the Linux sandbox, mouse and keyboard (built) |
| 6 | The commands test in `models check` and the warning |

Each step is tested and committed on its own.

**As built (step 1).** `tools.Session` holds one run's starting folder, what the person allowed for the rest of the run, and its background commands; helpers and agents used as tools share it. Each built-in call reports its needs from its arguments (`change`, `delete`, `secret`, `system`, `network`, `install`, `command`); the agent loop asks only for what is missing, grants it for the run on a yes for the task, and runs the call with an approved context. Paths are judged after links are followed, and every change runs inside an `os.Root` at the folder that bounds it, so a link swapped in later cannot lead it elsewhere. Temporary folders may be changed freely; deleting asks everywhere. Secrets, system folders and installs ask every time. On macOS commands run under `sandbox-exec` with a profile written per call: writes only to the allowed folders, temporary folders and caches; never to `.nexalware`, `nexalware.toml` or `.env`; no reading of keys; no internet unless allowed. Installs run outside the sandbox once approved. Linux has no sandbox yet (bubblewrap or Landlock comes later), so there, as on Windows, every command asks. The engine's folder is protected for the whole run. `agents_can_only_use` refuses every path, command folder and `write_folders` outside the owner's folders (temporary folders excepted); on macOS the sandbox also keeps commands from reading the rest of the home folder, apart from the settings and caches programs need. Helpers share the session, so the person's answers and the sandbox cover them too, and every file change holds a per-file lock for the run, so two helpers never change one file at once; commands are not locked. A live test has an agent split three bug fixes among three helpers. Agents with these tools get 50 steps and 30 minutes unless the developer sets limits. `[tools.files]` was removed, since it was never released.

**As built (step 2).** `ApprovalRequired.can_approve_always` and `ApprovalDecision.always`. *Always* is offered only when everything asked is a change, delete, internet or command need, the tool does not ask every time, and the call is not a repeat. The answers live in `.nexalware/approvals.json` (owner-only, written atomically), keyed by the name of the program's agent, the kind and the place; the engine reads them when each task starts, so `approvals forget` holds from the next task. They are a JSON file rather than database rows so the command-line tool can list and remove them without a running engine, and so they never mix with agent data. Folder rules are checked before saved answers, so a saved answer never reaches past `can_only_use` or `agents_can_only_use`.

Two changes came with step 2. **Folders in code:** `toolbox.computer`, `terminal` and `files` take `can_only_use=[...]`; left out it is the home folder and the starting folder. The session keeps what every list of the run has in common, the owner's included, so the strictest wins, and the agent is told the result. Reading system folders stays allowed, since programs need them and they hold nothing personal. On macOS, when the result is narrower than the home folder, the sandbox keeps commands from reading the rest of it. **Commands take turns:** a run-wide lock lets one command run alone, or file changes side by side (each still holding its per-file lock), so a helper's command never overwrites a file another helper is changing. Background commands are not covered, since they would hold the lock until stopped.

**As built (step 3).** On macOS, `questions` reads a command for what may make the system ask: AppleScript or JavaScript for Automation naming an app (`automation:<app>`), keystrokes and clicks through System Events (Accessibility), and `screencapture` (Screen Recording). The app named is the one macOS asks on behalf of, read from `__CFBundleIdentifier` or `TERM_PROGRAM`. If such a command is still running after 3 seconds, a `PROGRESS_KIND_SYSTEM_ASKING` event tells the person which window to answer; tools receive a way to do this through their context (`tools.WithTell`). A refusal is recognised from the command's output (-1743, -25211, "could not create image from display"), the model gets a note saying where to change it in System Settings and not to try again, and the session refuses the same question for the rest of the task. Installs name what and with what ("install ffmpeg with Homebrew"). `sudo` was already refused with the command shown to the person. Windows administrator prompts and screenless computers are left to step 3's follow-up, since there is nothing to detect without a sandbox there yet.

**As built (step 4).** Four built-ins, each also part of `toolbox.computer`:
- `screenshot` (`Touches: screen`, asks every time) captures the main screen with the system's own program (`screencapture` on macOS, PowerShell on Windows, `grim`, `gnome-screenshot`, `spectacle`, `scrot` or `import` on Linux), shrinks it to at most 1568 pixels on its longer side as a JPEG, and shows it to the model. Tools pass pictures through their context (`tools.WithPictures`); the agent loop moves them out of the tool result, which providers accept only as text, into one user message after the results, marked as what the screen showed, not instructions. If neither the agent's model nor its fallbacks can see pictures, the result says so and the run goes on. Memory keeps only a note, never the picture. The macOS Screen Recording question is handled as in step 3.
- `read_clipboard` and `write_clipboard` (`Touches: clipboard`, a new owner category that asks first by default, since clipboards hold passwords), at most 100,000 characters.
- `open` (asks first) opens a file in its usual app, an `http`, `https` or `mailto` link, or on macOS an app by name. Programs, scripts, installers and link files are refused, so `open` can never run code; files follow the same folder and secret rules as reading.
- `notify` shows a desktop notification without asking, at most 20 per task.

**Telling the person, wherever they are.** Messages for the person, such as a macOS window waiting for their answer, are `Progress` events, so every SDK receives them. In Python, `Agent(notifier=...)` receives each as a `Notice`; the default, `tell_in_terminal`, prints it, and a developer passes their own function to reach a web page, chat app or phone, or `None` for silence.

**As built (step 5).**
- **`web_search`** asks the run's models for their own search first: the cheapest tier whose model has the `web_search` feature (Anthropic's server tool, up to 3 searches a call) answers with a summary and its sources, and the search price (`web_search` in the catalog, per 1,000 searches) is added to the run's cost. When no model can search, it uses SearXNG at `127.0.0.1:8888` (or `NEXALWARE_SEARXNG_URL`, which must be on this computer). `nexalware agentos searxng install|start|stop|status|remove` runs it in Docker, bound to this computer only, and downloads nothing until asked. With neither, the error tells the person both choices.
- **`web_fetch`** keeps headings, code blocks, lists, tables and links (as Markdown, with full addresses), drops hidden and script content, reads PDFs with `pdftotext` (poppler), and returns long pages in parts of 30,000 characters that the model asks for by number.
- **`read_site`** reads up to 30 pages (default 10) under the starting address on the same site, four at a time, honouring `robots.txt`, at most 8,000 characters a page and 80,000 in all.
- **After the web:** once any agent of the run has read the web (`web_fetch`, `web_search`, `read_site`), changes in the starting folder ask first, and so do commands there, since a page can hide instructions. *Changed 2026-12-04, at the owner's request:* what was allowed before the web was read keeps counting, except letting commands use the internet, the way a page could send files away: that asks once more, saying why, unless it was allowed "always". An "always" answer always counts, so these questions can be answered "always" too. (Before, everything allowed before the web was read asked again, "always" included, and agents that read the web asked about nearly every command.)
- **Conversations:** when a run has a thread, "yes for the rest" lasts for every later task of that conversation (same agent, user and thread), until the person leaves or starts a new one; the engine keeps these answers in memory only, forgets a conversation idle for 12 hours, and keeps at most 1,000.
- **`leave_out`** on `toolbox.computer`, checked in the SDK and the engine: unknown parts and leaving out everything are refused.
- **Linux sandbox:** with bubblewrap installed and working, commands run with the whole system read-only, only their allowed folders writable, `.nexalware` and secret folders hidden, key files replaced with empty ones, `nexalware.toml` read-only, and no network unless allowed (which also cuts `localhost`). Bubblewrap cannot protect files that do not exist yet, so a `nexalware.toml`, `.nexalware` or `.env` a command creates in the starting or run folder is removed afterwards and the agent is told. Without bubblewrap, every command asks, as before. CI installs it.
- **Administrator prompts:** `sudo`, `doas`, `pkexec`, `runas`, `gsudo` and PowerShell's `Start-Process -Verb RunAs` are recognised as needing an administrator and refused with the command shown; output such as "requires elevation" or "are you root?" gets a plain note to ask the person to run it themselves.
- **No screen:** the engine checks for a desktop (`DISPLAY`/`WAYLAND_DISPLAY` on Linux, the Aqua session on macOS, `SESSIONNAME` on Windows). Without one, screenshots and clicks are refused with a note, and a command waiting for a system question tells the person at once.
- **CI** runs the engine's tests on Linux, macOS and Windows, and the Python SDK on all three.

**As built (after step 5, with the user).**
- **Changes shown as they happen:** `PROGRESS_KIND_FILE_CHANGED` (with `path`, a numbered diff of the changed lines, and lines added and removed) and `PROGRESS_KIND_COMMAND_RAN`. The Python SDK passes them to the agent's notifier as `Notice(kind="file_changed" | "command_ran")`; `tell_in_terminal` prints them like a code editor's change list, in colour when it can.
- **`install_program`** (part of `terminal`): installs only a fixed list of helper programs (bubblewrap, ffmpeg, poppler, xdotool, ydotool, wtype, grim, wf-recorder, scrot, wl-clipboard, xclip, libnotify), with Homebrew, winget or the Linux package manager, after asking. On Linux it uses `pkexec`, so the system asks for the password in its own window and the engine never sees it. With no such window, or when the install fails, it returns numbered steps for the person, and the model is told to ask them to say when they are done, then check again. Every "missing program" error points to it.
- **Bubblewrap on Ubuntu 24.04 and later:** AppArmor stops it from making sandboxes; `install_program` adds Ubuntu's documented profile (`/etc/apparmor.d/nexalware-bwrap`) with the person's password, or gives the steps. The sandbox switches on for the rest of the run and for later runs, with no restart.
- **Windows sandbox:** commands run in an AppContainer (`nexalware.agentos.commands`). The engine starts itself again with `NEXALWARE_APPCONTAINER` set; that copy starts the command inside the AppContainer with the same input and output, in a job that ends it with the engine. The AppContainer gets full access to the writable folders, read access to the command's folder and to the folders on `PATH` inside the home folder, and is denied `.nexalware`, `.env`, files that hold keys and changes to `nexalware.toml`. These rules stay on the folders (only processes of this AppContainer use them). No internet unless allowed (then `internetClient` and `privateNetworkClientServer`); `localhost` is never reachable. When the engine starts, a test command must write where allowed and fail elsewhere; if not, commands ask first as before. Verified only in CI so far.
- **Screen readiness:** before a screenshot, a recording or a click, the engine checks the screen is not locked or asleep (macOS session and display state, Windows' `LogonUI`, Linux's `LockedHint`) and, on macOS, that screen recording is allowed (`CGPreflightScreenCaptureAccess`; when not, macOS's question is shown with `CGRequestScreenCaptureAccess`). Any no from macOS opens System Settings at the right pane (Screen Recording, Accessibility or Automation) and tells the person what to turn on.
- **`record_screen`:** *changed 2026-12-05:* records in the background, up to an hour, into a file the agent may change, and returns at once so the agent and the person carry on; it stops by itself or with `stop_recording` (also from a later task, since recordings belong to the engine, not the task), and later tasks are told which recordings are going on or have finished. macOS records with `screencapture -v` without a limit and stops it with SIGINT, which saves the video; ffmpeg stops on `q`. Programs: `screencapture -v` on macOS, `ffmpeg` (gdigrab or x11grab) on Windows and X11, `wf-recorder` on wlroots Wayland desktops. GNOME on Wayland allows only its own recorder, so the person is told to press Ctrl+Shift+Alt+R.
- **Mouse and keyboard** are part of `toolbox.computer`.
- **Tested:** Linux in Docker (the full suite with bubblewrap; a real bubblewrap install as root that turned the sandbox on mid-run; the steps given to a user with no password window; Wayland on a headless Sway desktop with wtype and with ydotool 0.1), and a real 2-second recording on macOS.

**Step 6, as built:**
- **The commands test** gives the model `run_command` on a pretend Ubuntu computer and asks which Python is installed. Plain `python` is missing there and `python3` works, so a model that starts with `python` must read the error and try another way. It fails when the model answers without a command, runs the same command twice, does not finish in 8 steps, or answers with a version the output did not show. `models check` runs it right after the tools task and saves `features = ["tools", "commands"]` for models that pass.
- **The built-in catalog** marks `commands` only on models that passed it 3 times in a row (`TestLiveCommands`, `make live`): Claude Opus 5.5, Fable 5.2, Sonnet 5.5, Haiku 5.5 and gpt-oss-120b. Qwen 3.8 passed 1 of 3 on 2026-12-04.
- **The warning** is part of the run's `advice` when the agent has `run_command` (from `toolbox.computer` or `toolbox.terminal`) and its model, or every usable model behind its `nexalware/…` name, has not passed.
- **Choosing a model:** when a request offers `run_command`, the models that passed go first, cheapest first within the same tier group; the others stay as fallbacks. A `nexalware/<tier>` name still prefers its own tier over a lower one.

## Not done yet

To come back to, with the user:
- **The Windows sandbox does not work yet.** On CI's Windows Server, PowerShell inside the AppContainer reaches its folder (once started in the folder's long name, not a short one like `RUNNER~1`) but cannot load its own commands (`Set-Content` is not recognized), even with its module path and module cache moved inside the container. Until this is solved every command on Windows asks first. The check runs in the background, so the engine starts without waiting for it, and its reason is printed by `TestWindowsCommandsRunInTheSandbox`.
- **The password windows** (`pkexec`) on a real Linux desktop: Docker has no desktop to show them.

## Consequences

- AgentOS agents can do real work on a computer with one line of tools, and the developer writes no commands.
- The engine now runs arbitrary commands for agents. Its safety rests on the sandbox, the approvals and the person's answers, and its tests must cover escapes from the folder, the network, secrets, deletes and denied prompts.
- Every system has a sandbox: seatbelt on macOS, bubblewrap on Linux (installed on request), an AppContainer on Windows. Where it cannot work, commands ask first. The docs say this plainly.
- How well an agent uses the computer depends on its model. The commands test and the warning make that visible instead of surprising.
