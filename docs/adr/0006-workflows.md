# ADR 0006: Workflows: durable work that survives crashes and waits for people

**Status:** Proposed
**Date:** 2026-12-02

## In plain words

An agent chooses its own steps. A **workflow** is steps *you* choose, written as an ordinary function, and some of those steps may be agents.

What a workflow adds:
- **It survives crashes.** The engine records the result of every finished step. If the program, the engine or the machine restarts, the workflow continues where it stopped. Finished steps are never run again.
- **It can wait.** For a person's approval, an outside event or a timer, for minutes or for weeks, without a process staying alive.
- **It retries.** A failed step is retried with growing delays.
- **It can undo.** When a later step fails, earlier steps that declared an undo are reversed, newest first.

For example: when an invoice arrives, read it, check it against the purchase order, wait up to two days for a manager's approval, pay it, and send a receipt. If the payment fails for good, nothing has been paid, and the approval is not asked for again after a restart.

## Context

[ADR 0004](0004-agents-and-tools.md) gives agents: one model loop, within limits, lasting minutes. It postponed approvals that survive restarts to this ADR.

Real business processes need more than one agent run:
- they last hours or days
- they must not do something twice after a crash, such as paying an invoice
- people must approve some steps
- someone must be able to see what happened, step by step

**Approaches we considered:**

| Approach | Example | Verdict |
|---|---|---|
| A graph of nodes and edges | LangGraph | Rejected. Loops, branches and error handling need a second language beside the code, and it still needs durability underneath. A picture of a run can be drawn from its journal later. |
| Keep the process alive while it waits | Most agent toolkits | Rejected. A restart loses every wait, and a process per waiting workflow does not scale to weeks. |
| Run a workflow server | Temporal | Rejected as a dependency. It is a separate cluster, too heavy for a laptop or a Raspberry Pi. |
| Durable execution inside the engine | The model behind Temporal, Restate and DBOS | **Chosen.** Plain functions in the developer's language, with a journal in the engine. |

## Decision

### 1. A workflow is a function; its steps are journaled

```python
from nexalware_agentos import workflow, Retry, days

@workflow
def pay_invoice(ctx, invoice_id: str) -> str:
    invoice = ctx.step(read_invoice, invoice_id)
    order = ctx.step(find_purchase_order, invoice)
    if invoice.amount > 1000:
        decision = ctx.wait_for_approval(f"Pay {invoice.amount} to {invoice.supplier}?",
                                         approvers=["finance"], timeout=days(2))
        if not decision.approved:
            return "rejected"
    payment = ctx.step(pay, invoice, retry=Retry(attempts=5), undo=refund)
    ctx.step(send_receipt, payment)
    return "paid"
```

**How replay works:**
1. Each `ctx.step` runs its function once and the engine records the result in the run's **journal** before the workflow continues.
2. After a crash, the engine runs the workflow function again from the top. Each `ctx.step` that is already in the journal returns the recorded result at once instead of running.
3. The first step not in the journal runs for real, and the workflow carries on from there.

**The one rule developers must follow:** anything with an effect or a changing result goes inside `ctx.step`. That includes network calls, files, the time and random numbers. Code between steps must make the same decisions every time it runs. `ctx.now()` and `ctx.uuid()` give a time and an id that are journaled, so they are safe outside steps.

**Checks that catch mistakes:**
- Step results must be JSON-serialisable and at most 1 MiB.
- On replay the engine checks each step's position and name against the journal. A mismatch means the code changed under an open run. The run stops with `workflow_changed`, naming the step, instead of doing the wrong thing.
- `ctx.changed("fix-tax")` lets code change safely. It returns true in new runs and false in runs that started before the change, so both paths stay replayable.

**Honest about "exactly once".** A step can run twice if the worker crashes after the step finished but before the engine recorded it. No system can prevent that for outside effects. Each step therefore gets `ctx.idempotency_key`, made from the run id and the step's position. Pass it to payment and other APIs so they recognise a repeat.

### 2. Where things run

| Part | Does |
|---|---|
| **The engine's `workflows` module** | Keeps the journal, timers and schedules; waits for approvals and events; retries; hands work to workers; resumes after restarts |
| **A worker in the SDK** | Registers workflow and step functions, and runs them when the engine asks. As with tools ([ADR 0004](0004-agents-and-tools.md)), the developer's code runs in the developer's process. |

**The protocol** is one bidirectional stream per worker:

```proto
rpc Work(stream WorkerMessage) returns (stream WorkMessage);
```

1. The worker sends `Register` with the workflow and step names it can run.
2. The engine sends `Execute`: the run id, the workflow name, its input and the journal so far.
3. The worker replays the function. For each new step it sends `StepStarted`, runs the function, then sends `StepFinished` with the result or the error. It waits for the engine's `Recorded` before going on.
4. When the workflow waits, the worker sends `Waiting` (an approval, an event or a timer) and drops the execution. Nothing stays in memory. When the wait ends, the engine sends `Execute` again with the longer journal.
5. When the function returns, the worker sends `Finished` with the result.

**Several workers** may connect, on one machine or many. The engine gives each execution to one worker under a lease that the worker keeps alive with heartbeats. If a worker disappears, the lease ends after 30 seconds and another worker replays the run.

Starting, signalling and approving use ordinary calls: `StartWorkflow`, `SendEvent`, `Decide`, `ListRuns` and `CancelRun`.

### 3. What a workflow can do

| Call | Does |
|---|---|
| `ctx.step(fn, *args, retry=, timeout=, undo=)` | Runs one step, journaled. `retry` sets attempts and delays (default 3 attempts after 1, 2, then 4 seconds). Raising `Permanent(...)` fails at once without retries. |
| `ctx.run_agent(agent, message)` | Runs an agent ([ADR 0004](0004-agents-and-tools.md)) as one step. Its tools run as usual, and its final answer is journaled. |
| `ctx.wait_for_approval(prompt, approvers=, timeout=)` | Waits for a person. With no decision before the timeout, the answer is **rejected**, the same safe default as agent approvals. |
| `ctx.wait_for_event(name, timeout=)` | Waits for an outside event, such as a reply, a webhook or a device reading, sent with `SendEvent` to the run id or to a key the workflow chose. |
| `ctx.sleep(duration)` | Waits on a durable timer; a restart does not reset it. |
| `ctx.parallel(calls)` | Runs several steps at once; each is journaled. It stops at the first failure unless `settle=True`. |
| `ctx.child(workflow, input)` | Starts another workflow and waits for its result. |
| `ctx.now()`, `ctx.uuid()`, `ctx.changed(id)` | Safe time, ids and code changes, as in section 1 |

### 4. Starting and scheduling

**From code:**

```python
run = engine.start(pay_invoice, invoice_id="inv-123", id="invoice-inv-123")
```

`id` makes starting idempotent. Starting the same id while that run is open returns the open run, so a webhook delivered twice starts one workflow.

**On a schedule,** in `nexalware.toml`:

```toml
[workflows.schedules.morning-report]
workflow = "morning_report"
cron = "0 7 * * 1-5"            # 07:00 on weekdays
timezone = "Europe/London"
overlap = "skip"                # skip a start while the previous run is still open
```

Starts from device events and channels come later, with those modules.

### 5. Undo on failure

A step may declare `undo=`. If the workflow fails or is cancelled after such steps finished, the engine runs their undo functions **in reverse order**. This is the saga pattern. Undo steps are journaled and retried like any step. An undo that fails for good is reported as `undo_failed`, naming the step, because a person must then look at it.

### 6. Limits

| Limit | Default |
|---|---|
| Run time | 30 days |
| Steps per run | 1,000 |
| Step result | 1 MiB |
| Journal per run | 50 MiB |
| Cost per run | none; `max_cost_usd` caps the agent steps together |
| Nested child workflows | 3 levels |
| Kept after finishing | 30 days, then deleted |

A run that hits a limit fails with `limit_exceeded`, naming the limit, and its undo steps run.

### 7. Seeing what happened

- **The CLI:**
  - `nexalware agentos workflows list` and `show <run>` show each step, its attempts, its duration and the size of its result
  - `nexalware agentos workflows cancel` and `retry` act on a run
  - `nexalware agentos approvals list`, `approve` and `reject` handle waiting approvals
- **Logs:** one line per step attempt and one per run, with run id, workflow, step, outcome and duration. Inputs and results are never logged.
- **Results** are shown only when asked for, with `show <run> --results`, because they hold business data.

### 8. Security

- The journal holds business data. It stays in `.nexalware/agentos.db` on the developer's machine, readable only by its owner. Encryption at rest comes with the shared-service mode.
- Any client holding the engine token can start runs, send events and decide approvals. In v1 the engine runs on the developer's own machine, so that is one person or one team's services. Approver roles and an audit of who decided come with the shared-service mode, and the docs say so plainly.
- Events and step results have size limits. Text from them reaches an agent wrapped as data, never as instructions.

### Phases

| Phase | Builds | Done when |
|---|---|---|
| W1 | Journal in SQLite, the `Work` stream, `ctx.step` with retries, replay, leases, Python worker | A workflow killed half-way resumes after a restart without re-running finished steps |
| W2 | `sleep`, `wait_for_event`, `wait_for_approval` with timeouts, the approvals CLI | An approval waits across an engine restart and the run resumes when it is approved |
| W3 | Undo, `parallel`, child workflows, `ctx.changed` | A step that fails for good undoes the finished steps newest first |
| W4 | Schedules, `run_agent`, limits, retention, the workflows CLI | A scheduled workflow runs an agent, and the agent's cost counts against the run's budget |

W1 to W3 do not need agents. W4 needs Agent v0 from ADR 0004.

## Consequences

- **A new module, `workflows`,** with the `Work` stream and the calls in section 2. Existing calls are unchanged.
- **SQLite becomes the engine's store** for both agent memory and workflow journals, in one file. PostgreSQL comes with the shared-service mode.
- **Developers must follow one rule:** effects go inside steps. The journal check turns a broken rule into a clear `workflow_changed` error rather than a silent mistake, and the docs show the rule first.
- **The conformance suite gains workflow scenarios:** replay after a crash, retries, a permanent failure, undo order, a changed workflow, a wait across a restart, and starting the same id twice. Every SDK's worker must pass them.
- **Other SDKs** need a worker: the TypeScript and Go SDKs implement the same stream, and the conformance suite proves they replay identically.
