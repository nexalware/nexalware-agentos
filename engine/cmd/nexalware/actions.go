package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/user"
	"strings"
	"text/tabwriter"
	"time"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/actions"
)

const actionsUsage = `usage: nexalware agentos actions <command>

  list [-status unknown,running] [-agent a] [-user u] [-thread t] [-run id] [-limit 50]
                           list sensitive tool calls; unknown ones first, then the newest
  show <id>                everything recorded about one action
  resolve <id> -done|-failed -note "how you know" [-by name]
                           record what really happened to a running or unknown action, once`

var statusNames = map[agentosv1.ActionStatus]string{
	agentosv1.ActionStatus_ACTION_STATUS_REFUSED:           "refused",
	agentosv1.ActionStatus_ACTION_STATUS_AWAITING_APPROVAL: "awaiting_approval",
	agentosv1.ActionStatus_ACTION_STATUS_REJECTED:          "rejected",
	agentosv1.ActionStatus_ACTION_STATUS_EXPIRED:           "expired",
	agentosv1.ActionStatus_ACTION_STATUS_RUNNING:           "running",
	agentosv1.ActionStatus_ACTION_STATUS_DONE:              "done",
	agentosv1.ActionStatus_ACTION_STATUS_FAILED:            "failed",
	agentosv1.ActionStatus_ACTION_STATUS_UNKNOWN:           "unknown",
}

// actionsCommand runs nexalware agentos actions.
func actionsCommand(args []string) error {
	if len(args) == 0 {
		fail(actionsUsage)
	}
	switch args[0] {
	case "list":
		return listActions(args[1:], os.Stdout)
	case "show":
		return showAction(args[1:], os.Stdout)
	case "resolve":
		return resolveAction(args[1:], os.Stdout)
	case "help", "-h", "--help":
		fmt.Println(actionsUsage)
		return nil
	}
	fail(actionsUsage)
	return nil
}

// listActions prints the matching actions as a table.
func listActions(args []string, out io.Writer) error {
	flags := flag.NewFlagSet("actions list", flag.ExitOnError)
	statuses := flags.String("status", "", "comma-separated statuses, e.g. unknown,running")
	agent := flags.String("agent", "", "only this agent")
	who := flags.String("user", "", "only this end user")
	thread := flags.String("thread", "", "only this conversation")
	run := flags.String("run", "", "only this run")
	limit := flags.Int("limit", 50, "at most this many, up to 500")
	flags.Parse(args)
	req := &agentosv1.ListActionsRequest{Agent: *agent, User: *who, Thread: *thread, RunId: *run, Limit: int32(*limit)}
	for _, name := range strings.Split(*statuses, ",") {
		if name = strings.TrimSpace(name); name == "" {
			continue
		}
		st, ok := statusValue(name)
		if !ok {
			return fmt.Errorf("unknown status %q; use refused, awaiting_approval, rejected, expired, running, done, failed or unknown", name)
		}
		req.Statuses = append(req.Statuses, st)
	}
	client, ctx, closeConn, err := connect(engineAddress())
	if err != nil {
		return err
	}
	defer closeConn()
	res, err := client.ListActions(ctx, req)
	if err != nil {
		return err
	}
	if len(res.GetActions()) == 0 {
		fmt.Fprintln(out, "No actions match.")
		return nil
	}
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "STATUS\tWHEN\tTOOL\tAMOUNT\tAGENT\tID")
	for _, a := range res.GetActions() {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", statusNames[a.GetStatus()], when(a.GetCreatedMs()), a.GetTool(), amount(a), a.GetAgent(), a.GetActionId())
	}
	if err := w.Flush(); err != nil {
		return err
	}
	for _, a := range res.GetActions() {
		if a.GetStatus() == agentosv1.ActionStatus_ACTION_STATUS_UNKNOWN {
			fmt.Fprintln(out, "\nUnknown actions may or may not have happened: check each with `nexalware agentos actions show <id>`.")
			break
		}
	}
	return nil
}

// showAction prints everything recorded about one action.
func showAction(args []string, out io.Writer) error {
	id, rest := splitID(args)
	flags := flag.NewFlagSet("actions show", flag.ExitOnError)
	flags.Parse(rest)
	if id == "" {
		fail(actionsUsage)
	}
	client, ctx, closeConn, err := connect(engineAddress())
	if err != nil {
		return err
	}
	defer closeConn()
	a, err := client.GetAction(ctx, &agentosv1.GetActionRequest{ActionId: id})
	if err != nil {
		return err
	}
	printAction(out, a)
	return nil
}

// printAction writes one action as labelled lines, then what to do next if its outcome is open.
func printAction(out io.Writer, a *agentosv1.Action) {
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	line := func(label, value string) {
		if value != "" {
			fmt.Fprintf(w, "%s\t%s\n", label, value)
		}
	}
	var effects []string
	for _, e := range a.GetEffects() {
		effects = append(effects, actions.EffectName(e))
	}
	line("Action", a.GetActionId())
	line("Status", statusNames[a.GetStatus()])
	line("Tool", a.GetTool())
	line("Arguments", a.GetArgumentsJson())
	line("Amount", amount(a))
	line("Effects", strings.Join(effects, ", "))
	line("Agent", a.GetAgent())
	line("Run", a.GetRunId())
	line("User", a.GetUser())
	line("Thread", a.GetThread())
	line("Idempotency key", a.GetIdempotencyKey())
	if a.GetRepeat() {
		line("Repeat", "yes: the same call ran earlier in this run")
	}
	line("Approver", a.GetApprover())
	line("Reason", a.GetReason())
	line("Created", when(a.GetCreatedMs()))
	line("Decided", when(a.GetDecidedMs()))
	line("Started", when(a.GetStartedMs()))
	line("Finished", when(a.GetFinishedMs()))
	line("Output", a.GetOutputJson())
	line("Error", a.GetError())
	if a.GetResolved() {
		line("Resolved by", a.GetResolvedBy())
		line("Resolved", when(a.GetResolvedMs()))
		line("Note", a.GetResolutionNote())
	}
	w.Flush()
	switch a.GetStatus() {
	case agentosv1.ActionStatus_ACTION_STATUS_UNKNOWN, agentosv1.ActionStatus_ACTION_STATUS_RUNNING:
		fmt.Fprintf(out, "\nThis action may or may not have happened. Check where it went, e.g. by its idempotency key\n"+
			"%s, then record the outcome:\n  nexalware agentos actions resolve %s -done|-failed -note \"how you know\"\n",
			a.GetIdempotencyKey(), a.GetActionId())
	}
}

// resolveAction records the real outcome of a running or unknown action.
func resolveAction(args []string, out io.Writer) error {
	id, rest := splitID(args)
	flags := flag.NewFlagSet("actions resolve", flag.ExitOnError)
	done := flags.Bool("done", false, "it happened")
	failed := flags.Bool("failed", false, "it did not happen")
	note := flags.String("note", "", "how you know, e.g. \"bank shows transfer 8812 went through\"")
	by := flags.String("by", currentUser(), "who checked")
	flags.Parse(rest)
	switch {
	case id == "":
		fail(actionsUsage)
	case *done == *failed:
		return errors.New("say what happened: pass exactly one of -done or -failed")
	case strings.TrimSpace(*note) == "":
		return errors.New(`say how you know: pass -note "..."`)
	case strings.TrimSpace(*by) == "":
		return errors.New("say who checked: pass -by name")
	}
	outcome := agentosv1.ActionStatus_ACTION_STATUS_DONE
	if *failed {
		outcome = agentosv1.ActionStatus_ACTION_STATUS_FAILED
	}
	client, ctx, closeConn, err := connect(engineAddress())
	if err != nil {
		return err
	}
	defer closeConn()
	a, err := client.ResolveAction(ctx, &agentosv1.ResolveActionRequest{ActionId: id, Outcome: outcome, Note: *note, ResolvedBy: *by})
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Recorded: %s is %s.\n", a.GetActionId(), statusNames[a.GetStatus()])
	return nil
}

// splitID takes the action id from the front of the arguments, so flags may follow it.
func splitID(args []string) (string, []string) {
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		return args[0], args[1:]
	}
	return "", args
}

// statusValue finds a status by its name.
func statusValue(name string) (agentosv1.ActionStatus, bool) {
	for value, n := range statusNames {
		if n == strings.ToLower(name) {
			return value, true
		}
	}
	return 0, false
}

// amount formats an action's amount, or "" when it has none.
func amount(a *agentosv1.Action) string {
	if a.Amount == nil {
		return ""
	}
	return fmt.Sprintf("%g", a.GetAmount())
}

// when formats Unix milliseconds as local time, or "" for a step that has not happened.
func when(ms int64) string {
	if ms == 0 {
		return ""
	}
	return time.UnixMilli(ms).Local().Format("2006-01-02 15:04:05")
}

// currentUser names the person running the command, for -by.
func currentUser() string {
	if u, err := user.Current(); err == nil {
		return u.Username
	}
	return ""
}
