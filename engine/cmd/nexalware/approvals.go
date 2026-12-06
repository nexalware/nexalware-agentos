package main

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"text/tabwriter"

	"github.com/nexalware/nexalware-agentos/engine/internal/modules/tools"
)

const approvalsUsage = `usage: nexalware agentos approvals <command>

  list                     show what agents may always do on this computer, without asking
  forget <number>|all      ask again before it, from the next task on`

// approvalsCommand runs nexalware agentos approvals.
func approvalsCommand(args []string) error {
	if len(args) == 0 {
		fail(approvalsUsage)
	}
	switch args[0] {
	case "list":
		return listApprovals(stateDir, os.Stdout)
	case "forget":
		if len(args) != 2 {
			fail(approvalsUsage)
		}
		return forgetApproval(stateDir, args[1], os.Stdout)
	case "help", "-h", "--help":
		fmt.Println(approvalsUsage)
		return nil
	}
	fail(approvalsUsage)
	return nil
}

// listApprovals prints the saved "always" answers, numbered for forget.
func listApprovals(dir string, out io.Writer) error {
	saved, err := tools.LoadSaved(dir)
	if err != nil {
		return err
	}
	if len(saved) == 0 {
		fmt.Fprintln(out, "No agent may do anything always; every change outside a program's own folder is asked about.")
		return nil
	}
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "#\tAGENT\tMAY ALWAYS\tSINCE")
	for i, s := range saved {
		fmt.Fprintf(w, "%d\t%s\t%s\t%s\n", i+1, s.Agent, s.Words, s.When.Local().Format("2 Jan 2006"))
	}
	if err := w.Flush(); err != nil {
		return err
	}
	fmt.Fprintln(out, "\nTo be asked again: nexalware agentos approvals forget <number>, or forget all.")
	return nil
}

// forgetApproval removes one saved "always" answer by its number in the list, or all of them.
func forgetApproval(dir, which string, out io.Writer) error {
	saved, err := tools.LoadSaved(dir)
	if err != nil {
		return err
	}
	if which == "all" {
		if err := tools.WriteSaved(dir, nil); err != nil {
			return err
		}
		fmt.Fprintf(out, "Forgot all %d. Agents will ask again from their next task.\n", len(saved))
		return nil
	}
	n, err := strconv.Atoi(which)
	if err != nil || n < 1 || n > len(saved) {
		return fmt.Errorf("%q is not a number from nexalware agentos approvals list", which)
	}
	gone := saved[n-1]
	if err := tools.WriteSaved(dir, append(saved[:n-1:n-1], saved[n:]...)); err != nil {
		return err
	}
	fmt.Fprintf(out, "Forgot: %s may %s. It will ask again from its next task.\n", gone.Agent, gone.Words)
	return nil
}
