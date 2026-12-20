# ADR 0011: Finding tools when they are needed

**Status:** Proposed
**Date:** 2026-12-16
**Builds on:** [ADR 0010](0010-mcp-servers.md)

## In plain words

Some MCP servers offer hundreds of tools. Vercel's has 306. Today the engine sends the description of every tool to the model at every step. With Vercel, GitHub and Supabase connected, that is about 233,000 tokens: more than Groq's models can read (131,072), so every request fails with `no configured model for "nexalware/agent" can take this request`. Even when it fits, sending tools the model never uses makes each step slower and dearer.

With this change, the engine never sends every tool. For each message it picks the tools that fit the task, and the model can ask for more with one extra tool, `find_tools`:

```
 person: "My site is down, what happened?"

 before step 1  engine: reads the message and searches this person's tools
                → vercel__list_deployments, vercel__get_runtime_logs, … (loaded)
 step 1         model: vercel__list_deployments(...)    ← asks the person first, as always
 step 2         model: vercel__get_runtime_logs(...)
 step 3         model: "Your last deployment failed because ..."

 later: "and roll it back"
 step 1         model: find_tools("vercel roll back to previous deployment")
                → vercel__request_rollback, …          (added for the next step)
 step 2         model: vercel__request_rollback(...)
```

People describe the task, not the tool. Nobody says "call get_runtime_logs"; they say "my site is down". The design is built for that.

The developer writes nothing new:

```python
agent = Agent(tools=[github, vercel, supabase])   # finds tools by itself
```

## Context

The problem came from AgentOS Connect, a web app where each person connects their own services. Connecting Vercel made every request fail. The quick fix there was a fixed list of 24 Vercel tools (`use_only_these_tools`), but then a person who asks about firewall rules or sandboxes gets an agent that says it cannot. An app should not have to guess which tools its users will need.

The real case to design for is a company that builds its product on AgentOS. One engine serves thousands of its users. Each user connects different services, signs in with their own accounts, and may see different tools from the same server, since a server can offer different tools depending on the account's permissions. Users ask in their own words and do not know tool names.

Measured on 2026-12-15, for one user of AgentOS Connect, with the estimate the router uses (characters ÷ 3):

| Service | Tools | Tokens |
|---|---|---|
| Vercel | 306 | ~203,000 |
| GitHub | 49 | ~17,700 |
| Supabase | 37 | ~10,000 |
| Deepwiki + Hugging Face | 6 | ~2,600 |

Large agent systems solve this the same way: Anthropic's API has a tool search tool, and Claude Code loads tool details only when needed. Anthropic reported that this also made models pick the right tool more often when there are many: a model choosing among a few relevant tools does better than one choosing among hundreds.

Rules this must follow: security first (approvals and tool limits never change); nothing downloads by itself; setting names read as plain words; the engine works the same with every provider.

## Decision

### 1. Finding tools is on by default

```python
Agent(tools=[...])                                    # find_tools="always", the default
Agent(tools=[...], find_tools="when_there_are_many")  # only past 30 tools or 15,000 tokens
Agent(tools=[...], find_tools="never")                # send every tool at every step, as before
```

What is sent at each step:
- the developer's own function tools, and agents used as tools;
- built-in tools (files, terminal, computer and so on), and crew agent tools;
- each MCP server's `always_show_these_tools` (section 6);
- each server's most-used tools (section 4b);
- the tools picked from the person's message (section 2);
- the tools found earlier in the same conversation (section 7);
- `find_tools`.

Only MCP and driver tools are held back, because those are the ones that come in hundreds. A developer's own few tools are always there.

### 2. Picking tools from the person's message, before the first step

Before the first model call of every message, the engine searches the person's tools with their own words and loads the best matches: up to 8 tools, and only matches above a minimum score, so "hello" loads nothing. This search runs on the engine, takes about a millisecond and calls no model.

Most requests then start with the right tools already there, so they need no extra step. This is what makes "always" cheap enough to be the default.

### 3. What the model sees

One tool, run by the engine like the crew agent tools are:

```
find_tools(what: string, service?: string)
  Finds tools you do not have yet. Describe the task, e.g. "see why the
  last deployment failed" or "close a github issue". The tools found are
  added for your next step; then call them as usual.
```

It returns up to 5 tools, each with its name and the first line of its description, and adds them from the next step on. The model then calls them like any other tool, so their arguments are checked against their schemas as today.

When nothing matches well, it never returns an empty answer. It returns:
- the map of the person's services, with each one's groups of tools (the most common words in their names), so the model can browse instead: `find_tools(service="vercel")` lists Vercel's groups, and `find_tools(service="vercel", what="logs")` the tools in one;
- `can_be_connected`: services the app offers that this person has not connected yet and that match the search (section 14).

If the model calls one of the agent's tools that it has not loaded yet, by a name it knows from earlier in the conversation, the engine runs it as usual (asking first when the tool asks first) and loads it from then on; it never refuses a tool the agent was given only because it was not loaded.

The model is what turns a person's words into a good search. It understands that "my site is down" means deployments and logs, and writes its search that way.

The engine adds a short note to the instructions, so the model knows what exists, even for tools it has not loaded:

```
Your services (more tools can be found with find_tools):
  vercel   — hosts this person's websites. 300 tools: deployments, domains, projects, sandboxes, firewall, logs, …
  supabase — this person's database and sign-ups. 37 tools: tables, users, queries, …
  github   — 49 tools: issues, pull requests, repositories, workflows, …
```

Each line is built from, in this order:
- what the developer wrote in `MCP(..., about="hosts this person's websites")`, if anything;
- otherwise, the first line of the description the MCP server sends about itself when it connects (its `instructions`), cut to one short sentence and treated as information, never as instructions;
- the number of tools and the most common words in their names, always.

No model writes any of it. The note costs a few hundred tokens. Before this change there was no such note: the model learned what existed only by reading every tool's full description, and an app had to list its services in its own instructions (AgentOS Connect does). After it, the developer needs to write nothing; `about=` is optional and only makes the note clearer.

### 4. Search that understands tasks, not just tool names

Tool descriptions are written by programmers: `get_runtime_logs: Returns runtime logs for a deployment`. People write "my site is down" or "why is checkout broken". Word search alone misses some of that, so three things work together. None of them asks a model to write anything for the engine.

**a. Word search (always).** BM25 over each tool's name (split at `_` and capital letters, counted three times), its description and its parameter names, with plurals folded. No model, no download, no network.

**b. Most-used tools (on by default).** The engine counts, for each server, which tools are actually called, and keeps that server's 5 most-used tools ready for everyone (Anthropic recommends keeping the 3–5 most-used tools loaded). They are sent from the first step, like `always_show_these_tools`, so the tools people need most are already there, whatever words they use.
- A tool counts only once **at least 5 different users** have called it. One person's unusual activity never shows up for others.
- What is kept: the tool's name and, to count different users, a one-way hash of each user's label (keyed with the engine's secrets key, so it cannot be matched to a user outside this engine). Never messages, arguments or results. Shared with other users is only the result: which tools are in the top 5.
- Counts belong to one engine, so one company's usage never reaches another company.
- It learns from real use, so it gets better the more people use the app. A new app has no counts yet, and starts from `always_show_these_tools` and word search.
- Counts are kept by tool-list fingerprint (section 5), so a server that changes its tools starts counting again.
- Calls that were declined do not count; a tool counts when it ran.
- Turn it off with `nexalware.toml` `keep_most_used_tools_ready = false`.

Most-used tools are a bonus, never something the engine depends on:
- **They never slow a run.** A count is put on a background queue after a tool runs; the run never waits for it, and when the queue is full the count is dropped. Counts are written to disk in batches once a minute, never during a step.
- **Reading them is instant.** The top 5 of each tool list are kept in memory: one lookup, no disk, no network.
- **A failure changes nothing.** Missing, broken or unwritable counts log one warning, and the engine works from the other sources as if the feature were off.
- **They cannot make requests big.** At most 5 per server and 15 in all, and they are the first tools dropped when a request would be too big for the model.
- **They change nothing else.** They are only made ready: never run, never approved, never added if the agent was not given the tool. Permissions and approvals work exactly the same.
- **Tests prove it.** Every test passes with the feature off; one test breaks the counts file and checks runs still work; one checks it adds under 1 ms to a run.

**c. Search by meaning (opt-in).** When the owner sets an embedding model, either a provider's embedding API they configured or a local model downloaded with an explicit command, the engine also searches by meaning and merges the results. Never on by default, never downloaded by itself.

And for everything else, **the model writes its own searches** (section 3): it understands the person's words and turns them into a search with `find_tools`.

How well this works is measured, not assumed (step 1 and step 7): the test requests are written as people would say them, never with tool names.

### 5. Many users, each with their own tools

A company's app runs one engine for all its users. Each user has their own services, accounts and tools.

**Each search covers only this person's tools.** The engine searches only the tools of this run's agent, built for this user (`MCP(...).for_user(...)`, `Labels(user=...)`). One person's tools, custom servers or found tools never appear in another person's search, results or note.

**Indexes are shared where it is safe, and only by content.** The search index and the most-used counts are kept by a fingerprint of the tool list (a hash of every tool's name, description and schema), not by user or server address.
- A thousand users of the same Vercel server share one index, built once.
- A user whose account sees fewer GitHub tools gets a different fingerprint, and their own index.
- A user's private custom server gets an index only that content matches. Sharing by fingerprint shares only text that is identical, and every search still covers only the person's own agent's tools.
- When a server changes its tools, the fingerprint changes and a new index is built. Unused indexes are dropped after 30 days, and at most 200 are kept in memory, least recently used first.
- Index files are written with the same 0600 atomic writes as sign-ins. They hold tool descriptions only, never keys or account data.

**Most-used tools are shared by count, never by content.** Every user of the same tool list gets that list's 5 most-used tools ready (section 4b), but only tools that at least 5 different users called. The counts say which tools are popular, never who used them, when, or for what. A tool the person's agent does not have is never sent, even if it is popular with others.

**The company sets the rules; each user's tools follow them.** `use_only_these_tools`, `never_use_these_tools`, `always_show_these_tools` and approvals are set by the developer in code and apply to every user. A tool the company blocked is never found, for anyone.

**Found tools are per person and per conversation** (section 7), so two users in the same app never share them.

**Usage is counted per user.** The run log records, for each run, the tools picked, the tools found and the tokens of tool descriptions sent, labeled with the user. A company can see what tools cost and which ones its users actually need.

### 6. Choosing tools sent from the start

```python
vercel = MCP("vercel", url="https://mcp.vercel.com",
             always_show_these_tools=["list_projects", "list_deployments", "get_runtime_logs"])
```

For tools nearly every request uses. The name follows `use_only_these_tools` and `never_use_these_tools`, and the three mean different things:
- `use_only_these_tools`: the agent can never use any other tool of the server. Use it for security.
- `never_use_these_tools`: these can never be used, and **are never found by search** either.
- `always_show_these_tools`: these are sent at every step; the rest are picked or found.

### 7. Found tools stay for the conversation

A tool picked or found during one message stays loaded for the rest of that conversation (same user and `thread`), up to 40 tools; past that, the one loaded first is dropped. The engine needs no new storage for this: before the first step it loads the tools the conversation's memory shows were called, then the ones that match the new message. A person who asked about Vercel logs once does not wait for a search again in the next message. Found tools are kept with the conversation's memory, so they follow its rules: per user, per thread, and gone when the thread is forgotten.

### 8. Security does not change

- A tool that was picked or found asks before it runs exactly as it would if it had been sent from the start. Finding a tool is not permission to run it.
- `find_tools` runs on the engine, touches nothing outside it, and does not ask.
- Tool descriptions come from the MCP server and are treated as information, never instructions, as in ADR 0010. A server that hides instructions in its descriptions can at most change where its own tools rank in the search.
- Most-used counts need 5 different users, keep only a keyed hash of each user's label and no messages, arguments or results, and stay in one engine (section 4b). One user cannot make a tool popular for everyone by calling it many times.
- Crew agents search only the tools given to them.

### 9. Asking permission in plain words

More tools means more approvals for tools the person has never heard of. Today an approval shows `vercel__request_rollback(deploymentId="dpl_8xK…", projectId="prj_3Fa…")`: exact, but only a programmer understands it. Every approval must say, in words anyone understands, what the agent wants to do and why, without letting a tricked model hide what will really happen.

An approval has three parts:

```
Your assistant wants to use Vercel: Request rollback     ← the engine: what will run

Why:  Your checkout page stopped working after today's   ← the assistant's reason
      update, so this puts back the version before it.

  Deployment id:  dpl_8xK…                               ← the engine: the exact values
  Project id:     prj_3Fa…
⚠ This may change or delete something in Vercel.         ← the engine: warning
▸ Show exact details                                     ← the engine: the exact call
[Allow]  [Don't allow]
```

The engine only receives ids such as `prj_3Fa…`, so it shows them as they are. The assistant's reason can use the real names.

**1. The assistant explains, in plain words.** For every tool that asks before it runs, the engine adds one field to the tool's arguments: `why`, described to the model as one short everyday sentence telling the person why this is needed, with no tool names, ids, links or code. The engine takes it out before the tool runs, so the tool never sees it. It costs a few tokens per call and no extra model call. Limits: at most 200 characters, plain text only, no links. If it is missing or breaks a limit, no reason is shown, only the engine's parts.

**2. The engine says what will really run.** Built from the exact arguments, never from the model's words, and always shown:
- For built-in tools the engine knows the action and writes a full sentence: "Delete the file report.pdf in ~/Documents", "Send 120 USD to Ada", "Run `npm install` in ~/shop".
- For MCP tools: the service, the tool's title (the `title` the server gives it, or its name in words: `request_rollback` → "Request rollback"), and each argument with a readable label (`deploymentId` → "Deployment id"). Long values are shortened here and shown in full under "Show exact details".

**3. The engine warns, never the model.** A warning comes from what the engine knows: the tool's effects (money, deleting, sending messages, the internet) and the server's markers on the tool (`destructiveHint`: may delete or overwrite; `readOnlyHint`: only reads). Examples: "This can't be undone", "This sends a message other people will see", "This spends money".

What will run is the headline. The model's reason comes under it after "Why:", and the engine's facts and warning are always shown with it, never folded away. If a tricked model writes "just checking your settings" for a call that deletes a project, the facts and the warning still say "Delete project" and "This can't be undone". The exact call stays one click away for anyone who wants it.

`ApprovalRequest` gains `why` (the model's reason), `action` (what will run), `details` (readable names and values) and `warning`. `summary` and `arguments` stay as they are, so apps built on 0.2 keep working. AgentOS Connect and the terminal chat show the new card.

### 10. Speed and cost

| | Send every tool | Find tools (this design) |
|---|---|---|
| Tokens sent each step (the Connect example) | ~233,000 (does not fit) | ~5,000–15,000 (estimate) |
| Every tool reachable | Yes | Yes |
| Extra steps | None | Only when the most-used and picked tools were not enough |
| Extra model calls or spending | None | None: search and most-used counts run on the engine |

What it costs:
- **An extra step**, about 1–2 seconds on Groq, only when the most-used and picked tools were not enough and the model searches. Step 7 measures how often.
- **Prompt caching.** Providers that cache the start of a request (Anthropic) cache the tools first. Tools added during a run go at the end of the list and the list is never reordered, so only the part after the change is written to the cache again.
- **Agents with few tools** also start with only the matched ones. If that costs more steps than it saves, a developer sets `find_tools="when_there_are_many"`; step 7 shows where that line is.

### 11. Size errors say what happened

When the tools always sent are too big for every configured model, the error names the cause instead of `no configured model`:

```
the tools sent with this request (~233,000 tokens) are more than any configured
model can read (largest: 131,072). Biggest: vercel (~203,000 tokens, 306 tools).
Let the agent find tools (find_tools="always"), or turn some off with use_only_these_tools.
```

### 12. Visible to apps

- A `progress` event "Looking for tools: vercel roll back" is sent when the model searches, so apps can show it.
- The run log records `tools_picked`, `tools_found` and `tool_tokens` per step, with the run's labels.

### 13. Protocol

- `AgentSpec.find_tools`: `ALWAYS` (default), `WHEN_THERE_ARE_MANY`, `NEVER`.
- `McpServerSpec.always_show_these_tools` and `about`, and the same fields for drivers.
- `ApprovalRequest.why`, `action`, `details` and `warning` (section 9).
- `nexalware.toml`: `keep_most_used_tools_ready` (default true), and the embedding model setting for 4c.
- SDKs: Python first, then TypeScript and Go, with the same plain names.

### 14. Services that are not connected yet, new, or signed out

**Not connected yet.** An app can tell the engine which services a person *could* connect, with only a name and `about` text each. They cost nothing in normal requests: they are never in the services note. Only when `find_tools` finds nothing among the person's connected services does the engine search this list and answer with `can_be_connected`:

```
Ada: "save this summary in my notes"        (Notion not connected)
model: find_tools("save notes page")
engine: {"found": [], "can_be_connected": [{"service": "notion", "about": "pages and notes"}]}
model: "To save this in Notion, connect your Notion account."   → the app shows [Connect Notion]
```

When she connects it, the run carries on with Notion's tools, in the same run when the app supports it, else from her next message.

**Connected during the conversation.** The engine compares this run's services with the last run of the same conversation. Services that are new are marked `NEW` in the services note, so the model does not repeat an earlier "Notion is not connected". Their tools are indexed the moment they first connect.

**Signed out or expired: sign in when needed.** Today the engine connects every server before the first step, and a server whose sign-in expired makes the whole run wait for the person, up to 10 minutes, even for a question about another service. Instead:
- A server that needs a sign-in no longer holds up the run. It is marked in the services note: `vercel — sign-in expired; ask the person to sign in if you need it`, and its tools are held back.
- The person is asked to sign in only when the model needs that server, with the reason in plain words: "Your Vercel sign-in has run out. Sign in again so I can check your site."
- If they do not sign in, the agent answers with what it could do instead of the run failing.
- When a sign-in expires and the service gave no way to renew it, the engine logs it: `vercel sign-in for u1 expired; the service gave no way to renew it`.

### 15. How developers use it

Nothing new to learn. `Agent(tools=[...])` stays exactly as it is. An app with many users builds the agent for each message, with that person's services at that moment; building an agent takes under 0.01 seconds, so this costs nothing:

```python
def answer(person, message):
    agent = Agent(tools=services_for(person))          # their services right now
    return agent.run(message, labels=Labels(user=person.id, thread=person.chat_id))
```

Services connected a minute ago are in the next message's agent, and the conversation's memory carries over.

## As built

Where the code differs from the sections above, this is what it does (2026-12-19):

- **Most-used tools (4b).** The setting is `[agents] keep_most_used_tools_ready`. Counts are in `tool-counts.json` in the engine's own folder, readable only by its owner. Without `NEXALWARE_SECRETS_KEY` in `.env` they stay in memory and end with the engine. A call counts only when it succeeded and the run has a user label. The tools kept ready are also limited to about 3,000 tokens in all, because small AI plans allow only 7,000 to 8,000 tokens a minute.
- **Size errors (11).** The most-used tools are dropped first and the step is tried again. If it still does not fit, the person sees "I have too many tools switched on to answer this, so I had to stop. Please ask the app's team to turn some off." The service, the sizes and the setting to change go to the developer's log and terminal.
- **Visible to apps (12).** The person sees "Looking for the right tool in Vercel…", once per service in a run, without the search words. The log has one line per run, not per step, with `tools_picked`, `tools_ready`, `tools_found`, `tool_tokens` (estimated, added up over the steps) and `user`.
- **Not connected yet (14).** `AgentSpec.can_be_connected` takes a name and an `about` for each service; those the agent already has are skipped. The app gets a `SERVICE_CAN_BE_CONNECTED` progress event with the service's name when no connected tool fits, or when the model asks for that service. When connected tools were found too, the model sees the other service but the person is not asked. The exception: when the search names the service ("find pages in Notion"), or the person's message names it and it fits the search, the person is asked at once, since a model often says "connect Notion" without the second search that would show the button. For the same reason, when a run ends, no tool did any work, and both the person and the answer name the service, the app gets the event then. The agent carries on from the next message, not in the middle of the same one.
- **Connected during the conversation (14).** The last run's service names are kept with the conversation's memory and deleted when the thread is forgotten. Agents without memory get no `NEW` mark.
- **Approvals (9).** A tool that has its own `why` argument keeps it and shows no reason. Reading files never asks for a reason, because it only asks the person in rare cases. The reason is removed before the call runs, so the tool, the action log and the check for repeats never see it. Servers' marks only change the warning, never whether the person is asked; a tool marked both "only reads" and "can delete" gets the stronger warning. The terminal chat has the new card; AgentOS Connect gets it when it moves to 0.3.0.
- **Python options.** `Agent(find_tools=..., can_be_connected={"notion": "pages and notes"})`, and `always_show_these_tools` and `about` on both `MCP` and `Driver`.

## Not in this step

- Using a provider's own tool search (such as Anthropic's) when the model is from that provider. The engine's search works with every provider, so it comes first.
- Letting each end user change `always_show_these_tools` for themselves. Apps can already build each user's `MCP(...)` with their own choices.

## Steps

1. **Word search, picking from the message, and `find_tools`.** Built in the agents module next to the crew agent tools, with the default `ALWAYS`, the services note with `about=` (section 3) and the setting.
   - Tests with the real tool lists of Vercel, GitHub and Supabase saved as test files, and about 60 requests written the way people talk: "my site is down", "who hasn't reviewed my PR yet", "the signup table is missing users".
   - Each must find the right tool in the top 8 from the message, or the top 5 from a model-style search. The target is 90%; word search alone sets the baseline.
2. **Most-used tools.** Counts per tool-list fingerprint, the 5-user minimum, the top 5 sent from the start, and the setting to turn it off. Tests: a tool used by 4 users is not shared and by 5 is; one user calling a tool many times counts once; declined calls do not count; no message, argument or result is stored.
3. **Many users.** Indexes by fingerprint, per-user search, found tools per user and thread, `always_show_these_tools`, the clear size error and the run log fields. Tests: two users with different tool lists never see each other's tools, a blocked tool is never found, and the same tool list is indexed once.
4. **Plain-words approvals** (section 9). The `why` field, the engine's sentences for built-in tools, readable labels for MCP arguments, warnings from effects and tool markers. Tests: a model sentence that is missing, too long or has a link is not shown; `why` never reaches the tool; a destructive tool always shows its warning whatever the model wrote.
5. **Not connected, new and signed-out services** (section 14). `can_be_connected`, `NEW` in the note, sign in when needed, the expired sign-in log. Tests: a GitHub question with an expired Vercel sign-in answers at once; a Vercel question asks for the sign-in, then continues; a normal request carries no tokens for services that are not connected.
6. **SDKs and docs.** Python, then TypeScript and Go. A page on docs.nexalware.com: "Agents with many tools".
7. **Measure with real models.** Run the step 1 requests through Groq (`gpt-oss-120b`, `qwen3.8-27b`) and one Anthropic model, three ways: every tool sent (where it fits), a fixed list, and this design. Record success, steps, tokens, time and cost. Also check how often each model writes a clear `why` sentence. Adjust the limits from the results, and decide from the results whether search by meaning (4c) is worth offering.
8. **Use it in AgentOS Connect.** Remove the fixed `VERCEL_TOOLS` limit, so every Vercel tool can be found again, show the "Looking for tools" progress in the chat, pass each service's `about` text, and show the new approval card.

## Consequences

- Agents can use servers of any size on any configured model, including ones with small context windows.
- Requests get much smaller, so they are faster and cheaper; the extra step happens only when the tools picked from the message were not enough.
- People can ask in their own words; the search is built and tested for tasks, not tool names.
- One engine can serve many users with different tools without mixing them, and the cost of indexing is paid once per tool list, not per user.
- How well the agent uses tools now depends on search quality, which steps 1, 2 and 5 measure instead of guessing.
- Apps no longer need to cut tools to fit; `use_only_these_tools` goes back to being a security setting.

### Keeping the tools of a conversation (20 December)

Providers read a conversation at about a tenth of the price when it starts with the same text as last time, and the tool list comes first. Every added tool therefore made the whole conversation full price again, and tools found but not used were forgotten between messages. Now:

- A thread keeps the tools its last run had, in the same order (`agentos_memory_tools`).
- Later messages load matching tools only when they name the service; `find_tools` gets any other.
- A tool found during a run still costs one full read of the conversation, once.

A person can also approve all reading of one service for the rest of the run or conversation (`all_reading`), where the service itself marks the tool as only reading. Tools that spend money or write to people never qualify.
