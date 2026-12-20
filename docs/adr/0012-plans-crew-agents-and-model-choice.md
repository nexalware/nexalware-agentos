# ADR 0012: Plans, crew agents working in parallel, and choosing models

**Status:** Accepted, steps 1 to 6 built
**Date:** 2026-12-16
**Builds on:** [ADR 0004](0004-agents-and-tools.md) (agents), [ADR 0006](0006-workflows.md) (durable steps), [ADR 0011](0011-find-tools-when-needed.md) (finding tools)

## In plain words

People do not send one tidy task at a time. They write:

> "My website is not connecting, please check and fix it, and once you're done write a note of what you did and send an update to all my users."

That is four tasks with an order and a condition: do not tell users it is fixed unless it was. Or they send three tasks that have nothing to do with each other and expect all three done quickly.

With this change:
- **The model plans, the engine keeps the plan.** For a request with several tasks the model writes a short plan. The engine stores it, decides what may run now, tracks every task, and never lets a task run before what it waits for.
- **Independent tasks run at the same time.** Each in its own crew agent, and each result reaches the person as soon as it is ready.
- **After a "no" or a failure, the agent asks before going on.**
- **The right model for each job.** The best available model plans and leads; very expensive models are never chosen by themselves.

The developer writes nothing new: every agent can plan.

```
Ada: "check why my site is slow, summarise my open GitHub issues,
      and tell me how many people signed up this week"

plan: 1 site (Vercel)   2 issues (GitHub)   3 sign-ups (Supabase)    ← none waits for another

 0s  three crew agents start together
 8s  ✓ Sign-ups: 214 this week                      ← shown at once
12s  ✓ GitHub: 7 open issues, 2 urgent …
41s  ✓ Website: slow because … (the fix needs your approval)
```

Ada waits as long as the slowest task, 41 seconds, not the 61 seconds of doing them one after another, and reads each answer as it arrives.

## Context

An agent today is one model loop. It can start crew agents (`start_crew_agent`, up to 4 at once by default), but only when the model thinks of it, and nothing outside the model remembers what was asked, what is done and what must wait. In a long run a model can forget a task, do them in the wrong order, or send "all fixed" to users when the fix failed. When a person declines an action, the engine tells the model, and the model carries on as it sees fit.

The user set these rules for this design:
- Planning must be built in. Developers will not remember to add it, and agents must work properly without them doing anything.
- After a person says no, or a task fails, the agent asks the person before it carries on.
- Crew agents must be efficient and reliable, with fallbacks.
- The best model must be used for planning and leading, because a cheap model that produces useless work costs more. But very expensive models, such as Claude Fable 5.2 at $8 in and $40 out per million tokens, are never chosen by themselves, and this must hold for models that do not exist yet.

## Decision

### 1. Every agent can plan

`plan` is a built-in tool, run by the engine like `find_tools` and the crew agent tools, given to every agent. Its description tells the model: *"Use this when the request has more than one task. For one task, just do it."* A request with one task never touches it; the only cost is its description, about 150 tokens.

### 2. What a plan is

```
plan([
  {"id": 1, "task": "Find out why the website is not connecting"},
  {"id": 2, "task": "Fix it",                              "after": [1]},
  {"id": 3, "task": "Write a note of what was found and done", "after": [2]},
  {"id": 4, "task": "Send the update to all users",        "after": [2], "only_if": "task 2 worked"}
])
```

- `after` says which tasks must finish first. It is a field the model writes, never a word the person must type. The model reads it from the request ("once you're done") or from meaning: the note needs the fix first even when nobody says so.
- `only_if` is a condition on earlier results, checked by the lead before the task starts.
- The model can change the plan as it learns, by calling `plan` again; tasks already done keep their status.

The engine checks every plan and sends it back to the model to fix when:
- a task waits for itself, or tasks wait for each other in a circle;
- a task waits for an id that does not exist;
- there are more than 20 tasks.

Two safety rules the engine adds by itself:
- **When unsure, wait.** Running one after another is slower but safe; running in parallel by mistake can be harmful.
- **Two tasks that change the same service never run at the same time**, even when neither waits for the other.

### 3. Where the plan lives, and how the engine knows what is done

The plan is stored in the engine's database, `.nexalware/agentos.db`, next to the conversation's memory, under the run's user and thread. It is a workflow (ADR 0006) whose steps the model wrote instead of the developer.

Every task has a status that **only the engine sets**: `waiting`, `working`, `done`, `failed`, `needs the person`, or `skipped`. The model never marks a task done by saying so; the engine does when the task's crew agent reports back.

At every step the model is shown the current plan in a few lines, so even in a long run it cannot forget a task.

| Question | Answer |
|---|---|
| The engine restarts in the middle | The plan is in the database. When the person says "continue", it resumes from the first task that is not done. |
| Could it send the email twice? | No. Every action that changes something is in the action log with its result. A task resumed after a restart never repeats an action that already ran. |
| A task fails | Every task that waits for it is `skipped` and never runs on a failed or missing input. The plan pauses (section 5). |
| The app wants to show progress | A `plan` event is sent every time a status changes. |

### 4. Independent tasks run at the same time

When tasks are ready to start (nothing they wait for is unfinished), **the engine starts them**, each as a crew agent, instead of hoping the model remembers to. The lead model merges the results at the end.

- At most 4 run at once (`crew_agents`, the current default). When the provider's rate limit is hit, the engine runs fewer at once instead of failing.
- Each result is sent to the app the moment its task is done, so the person reads the first answer while the others still work.
- Approvals from parallel tasks name their task: "Task 1 · Website: Roll your site back…".
- Total tokens are somewhat higher than doing the tasks in one agent, because each crew agent has its own small conversation; each carries only its own task and tools, and step 6 measures the difference.

### 5. After a "no" or a failure, pause and ask

When the person declines an action, or a task fails after its retry (section 6), **the whole plan pauses**:
- no new task starts;
- crew agents already working may finish a step that only reads, then wait;
- nothing that changes anything runs while the plan is paused.

Then the agent tells the person what happened, in plain words, and asks:

```
"I couldn't fix the domain: Vercel says the DNS records are managed by your domain
 provider, and I can't reach it. The note was going to describe the fix.
 [Try another way]  [Write the note with what I found]  [Stop here]"
```

- Tasks that waited for the failed one never run unless the person chooses so ("Write the note with what I found").
- If nobody answers, nothing more runs. The plan stays saved; "continue" later picks it up.
- **"Don't allow" may come with a reason.** Approval cards get an optional "Why?". The reason reaches the model (the engine already passes it on: "it was declined: …"), so the agent can offer another way instead of giving up, does not suggest the same thing again in other words, and the reason is kept in the action log.

### 6. Crew agents that finish their task

| Problem | Design |
|---|---|
| Too much to carry | A crew agent gets only its task, the results of the tasks it waited for, and its own `find_tools` over the tools it was given. A small context is faster, cheaper and makes fewer mistakes. |
| The model fails or is rate limited | Each step already falls back to the next suitable model; this stays. |
| The task itself fails | The engine retries the task once with a stronger model. If that fails too, the task is `failed` with the reason, and the plan pauses (section 5). |
| Stuck or too slow | Each crew agent has its own time, step and cost limits, inside the parent's. A stuck one is stopped and its task marked `failed`, instead of holding up the rest. |
| A retry repeats an action | A retry never repeats an action that already ran (section 3). |
| Long, messy results | A crew agent reports back in a fixed shape: done or failed, a short summary, the key facts. Not pages of raw logs. |

### 7. Several crew agents and the same tools

| Case | What happens |
|---|---|
| Tools that only read | Run at the same time. When two crew agents make the exact same read a few seconds apart, the second gets the first's result instead of calling the service again. |
| Tools that change things | One at a time per service, per person. A second change waits until the first is finished. |
| Exactly the same change twice | Runs once; the second crew agent gets the first one's result, and the person approves it once. The engine already recognises identical calls by a fingerprint of their arguments. |
| The service's own limits | At most a few calls at once to any one service, so crew agents cannot get the person's account blocked. |

Whether a tool only reads comes from what the engine knows (built-in tools, effects set by the developer) and from the MCP server's own marks on the tool (`readOnlyHint`, `destructiveHint`). A tool with no marks is treated as one that changes things.

### 8. Choosing the model for each job

**The right model per role.**

| Role | Model |
|---|---|
| Planning and leading crew agents | The strongest available model that is marked as good at leading (`helpers` in the catalog), **best first**, never downgraded to save money. |
| A crew agent | A strong model that calls tools well; one step stronger when its task is retried. |

Today `nexalware/agent` tries the standard tier before the frontier tier. For planning and leading this order flips to best first.

**Only from the owner's own keys.** Models come only from providers the owner configured ("My keys only"); keys never go anywhere else. With only Groq, the best lead is `gpt-oss-120b`; Groq's Qwen model is not marked as good at leading, so it never leads. The paid Nexalware Backup add-on can add stronger models for owners who turn it on.

**Very expensive models are never chosen by themselves, now or later.** This is a rule, not a list of names, so new models are covered:
- **A `premium` tier above frontier.** Models in it are used only when a developer names them, for example `model="anthropic/claude-fable-5-2"`. Fable 5.2 moves there. A very expensive model added to the catalog later goes there from its first day.
- **A price ceiling.** Even a model wrongly put in a normal tier is never chosen by itself when its output costs more than **$25 per million tokens**. That allows Opus 5.5 ($20) and keeps out Fable 5.2 ($40). The owner can change it in `nexalware.toml`.
- **A test** fails if any premium model, or any model over the ceiling, can be chosen without being named, so a catalog update can never make every customer's agents several times dearer.

**Honest when the models are too weak.** When the only models available are weak at leading, the engine says so at start and in `nexalware agentos models check`: "Plans and crew agents work best with a stronger model. You have Groq only; add an Anthropic or OpenAI key for better results on requests with several tasks." It never quietly delivers worse work.

**Cost limits stay honest.** When `max_cost_usd` is too low for the best model, the run stops and says so. It never switches to a weaker model behind the person's back.

### 9. Thinking before acting, where it pays

Newer models can think before they answer. It makes plans, tool choices and recovery after a failure noticeably better, and costs more tokens and time. The engine uses it where it pays:

| Moment | Thinking |
|---|---|
| Writing the plan, leading crew agents | High |
| After a failure or a "no", and before an action that deletes, sends to many people or spends money | On |
| Simple steps, such as reading a list or fetching logs | Off or low |

The engine sets a reasoning level on each model request and translates it into each provider's own setting. Models that cannot think get the request without it.

### 10. Messages to many people

Sending to many people is treated like spending money:
- It always needs its own approval, which can never be given "for the rest of this chat".
- The approval says how many people and shows the message: "Email your update to 4,312 people. ⚠ This sends a message to many people and cannot be taken back."

### 11. Visible to apps

- `plan` events: the plan and every status change, for a live checklist.
- `task_result` events: each task's result as soon as it is done.
- Approvals carry the task they belong to.
- The run log records the plan, each task's model, steps, tokens, cost, retries and outcome, labeled with the user, so a company can see what each kind of request costs.

### 12. Protocol

- Events: `plan`, `task_result`; `ApprovalRequest.task`.
- Approval answers: the existing `reason` field, now shown in apps as the optional "Why?".
- Pause answers: `continue`, `try_another_way` (with the person's words), `use_what_you_have`, `stop`.
- Catalog: the `premium` tier. `nexalware.toml`: `most_per_million_output_tokens` (default 25).
- SDKs: Python first, then TypeScript and Go.

## As built

Where the code differs from the sections above, this is what it does (2026-12-19):

- **Choosing the model (8).** A simple message uses the everyday model, as before. The strongest model takes over for the rest of the run once the agent leads several tasks; using it for every message would double the cost of simple questions. Crew agents stay on the everyday model. A model or tier named by the developer is always kept.
- **Premium models.** When a named premium model fails, the engine does not put another in its place unless the owner lists `fallback_models`. `nexalware/premium` is refused: a premium model is used only by its own name.
- **Price limit.** `[models] most_per_million_output_tokens`, 25 by default. It looks at the dearest output price, including the price for long prompts. A model without a price is allowed, because the owner added it. When the limit is what leaves no model, the error says so.
- **Weak models.** The message is in the engine's log once at start, and in `nexalware agentos models check`.
- **Thinking (9).** The catalog lists the levels each model accepts. Normal steps keep the model's own default instead of a lower level, and a run raises it to high once and never lowers it, because each change makes the provider read the whole conversation again at full price. It is raised when the agent leads several tasks, after a "no", after two failed tool calls, when the agent searched for and found a tool its service marks as deleting, and from the start when the developer's own tools spend money or send messages.
- **Plans (1, 2).** Two tools, `make_plan` and `decide_plan`, given to every agent whose model is marked as able to lead crew agents; a weaker model does the work itself, as before. When a weaker model writes the first plan, the strongest model checks it against the request before anything starts.
- **Showing the plan to the model (3).** The plan comes back with each `next_result`, not with every step, because changing the conversation's start on each step would make the provider read it all again at full price. A model that stops while tasks still work is sent back to its plan, at most three times.
- **Saving (3).** A plan is saved only when the agent's memory is on, per agent and conversation, and is deleted with the conversation. After a restart nothing starts by itself: the person says to carry on. A change that may or may not have happened pauses the plan.
- **Order.** While tasks are left, the lead cannot make changes itself; it adds a task instead. Once they have all ended it still cannot repeat what they did, even with other words: a live run emailed everyone twice that way. Once a plan is made, its tasks start even when another model answers for a moment.
- **Limits (4, 6).** Each task has 60% of the run's time. A provider's rate limit lowers how many crew agents work at once, never below one. A task that ran out of time is not tried again.
- **Pause (5).** Nothing starts, and nothing is changed, until the person writes again. Their answer goes through `decide_plan`: `start`, `retry`, `skip`, `done`, `continue` or `stop`, with a note in their own words. `done` is for a task the person did themselves: the tasks after it can then start. `continue` is refused when no task is waiting, so the agent cannot treat a failed plan as finished and do the rest outside it. These take the place of the pause answers in section 12.
- **The same tools (7).** Sensitive calls run one at a time across the whole crew, not one per service. A change already made for the plan is not made again, and its first result is given instead. Commands and service tools without marks may only read, so those go through the existing question about repeats. Sharing the result of identical reads is not built.
- **Many people (10).** From 10 recipients on. The engine counts the lists of recipients in the call; a tool with no list, such as "email all users", cannot be counted and goes through the normal approval. A developer's `run_without_asking` still applies.
- **Events (11, 12).** One event, `plan`, carries every task with its status and result; there is no separate `task_result`.

## Not in this step

- The developer writing the plan themselves: that is a workflow (ADR 0006).
- Plans that wait for days for an outside event: ADR 0006 again.
- Turning planning off per agent: added only if someone needs it.

## Steps

1. **Model choice** (section 8): the `premium` tier, the price ceiling, best-first for leading, the weak-models warning, honest cost stops. Test: nothing premium or over the ceiling is ever chosen without being named.
2. **Thinking per role** (section 9), for each provider that supports it.
3. **The `plan` tool and storage** (sections 1–3): checks, statuses set only by the engine, the plan shown at every step, resume after a restart without repeating actions.
4. **Parallel tasks** (section 4) on the existing crew agents, with streamed results and fewer at once under rate limits.
5. **Pause and ask** (section 5) and the "Why?" reason; **messages to many people** (section 10).
6. **Reliable crew agents and shared tools** (sections 6–7): small context, retry on a stronger model, own limits, fixed report shape, reads together, changes one at a time, identical calls once.
7. **Measure.** Requests with several tasks, both dependent ("check, fix, then tell my users") and independent ("site, issues, sign-ups"), through Groq and Claude models. Record: was the plan right, did it ask where it should, did it never send before fixing, time, tokens and cost.
8. **SDKs, docs, and AgentOS Connect**: a live checklist, task results as they arrive, the "Why?" box, the pause choices.

## Consequences

- Requests with several tasks are done in a sensible order, the engine enforces it, and nothing is sent or changed on a failed result.
- Independent tasks finish in the time of the slowest one, and people read each answer as it arrives.
- People stay in control after anything goes wrong.
- Planning quality still depends on the model; the engine limits the damage of a bad plan, and step 7 measures it.
- Running tasks in parallel uses somewhat more tokens in total, in exchange for much shorter waits.
- Costs stay predictable: the strongest suitable model is used, but never a premium one unless a developer names it.
