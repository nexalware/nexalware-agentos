package agents

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
	"github.com/nexalware/nexalware-agentos/engine/internal/tidy"
)

const (
	mostWait          = 60 * time.Second
	mostToolRepairs   = 3
	toolNoteStart     = "Your last reply was not accepted: "
	toolSlipForPerson = "I got stuck working out how to do this, so I stopped to be safe. Please try again, and if you can, " +
		"add a little more detail about what you need. If it keeps happening, let the app's team know."
)

var (
	notSentTool   = regexp.MustCompile(`tool '([^']+)'[^']*not in request\.tools`)
	badParameters = regexp.MustCompile(`parameters for tool (\S+) did not match schema:?\s*(.*)`)
)

// refusedTool reads the tool a provider refused because the request did not offer it.
func refusedTool(err error) (string, bool) {
	e, ok := models.AsError(err)
	if !ok || e.Code != models.CodeRejected {
		return "", false
	}
	m := notSentTool.FindStringSubmatch(e.Detail)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// refusedArguments reads the tool whose arguments a provider refused, and why.
func refusedArguments(err error) (string, string, bool) {
	e, ok := models.AsError(err)
	if !ok || e.Code != models.CodeRejected {
		return "", "", false
	}
	m := badParameters.FindStringSubmatch(e.Detail)
	if m == nil {
		return "", "", false
	}
	return m[1], strings.TrimSpace(m[2]), true
}

// repairArguments returns the note that tells the model what was wrong with a tool call's arguments, once per tool.
func (r *run) repairArguments(name, why string) (string, error) {
	key := "arguments of " + name
	if r.repaired[key] || len(r.repaired) >= mostToolRepairs {
		return "", &models.Error{Code: models.CodeRejected, Message: models.RefusedForPerson, ForDeveloper: fmt.Sprintf(
			"the model called %s with wrong arguments again after it was told what was wrong (%s); the run was stopped so "+
				"it does not keep repeating. A stronger model avoids this.", name, why)}
	}
	if r.repaired == nil {
		r.repaired = map[string]bool{}
	}
	r.repaired[key] = true
	r.log.Warn("the provider refused a tool call's arguments; the model was told why and the step repeated once", "tool", name, "why", why)
	if len(why) > 300 {
		why = tidy.Cut(why, 300) + "…"
	}
	return fmt.Sprintf("%syour call to %s did not follow its rules (%s). Call it again with every required argument "+
		"filled in, or do it another way.", toolNoteStart, name, why), nil
}

// repairTool readies what a refused tool name meant, at most once per name, and returns the note for the model.
func (r *run) repairTool(name string) (string, error) {
	stop := &models.Error{Code: models.CodeRejected, Message: toolSlipForPerson}
	if r.repaired[name] || len(r.repaired) >= mostToolRepairs {
		stop.ForDeveloper = fmt.Sprintf("the model called the tool %q again after the engine readied it; the run was stopped "+
			"so it does not keep repeating. A stronger model avoids this.", name)
		return "", stop
	}
	if r.repaired == nil {
		r.repaired = map[string]bool{}
	}
	r.repaired[name] = true
	if service := r.laterOf(name); service != "" {
		return fmt.Sprintf("%s%s needs the person to sign in first. Call find_tools with service %q; they are asked to "+
			"sign in and its tools are found.", toolNoteStart, service, service), nil
	}
	if service := r.spec.connectableOf(name); service != "" {
		return fmt.Sprintf("%s%s is not connected. Call find_tools with service %q; the person is asked to connect it.",
			toolNoteStart, service, service), nil
	}
	if full, ok := r.toolNamed(name); ok {
		r.load(full)
		r.log.Warn("the model called a tool that was not sent; it was loaded and the step repeated once", "tool", name, "loaded", full)
		return fmt.Sprintf("%sthe tool %q is ready now; its exact name is %q. Call it by that name.", toolNoteStart, name, full), nil
	}
	var ready []string
	if r.spec.findTools {
		for _, h := range r.spec.search.Search(name, foundPerSearch, r.mayFind) {
			r.load(h.Name)
			ready = append(ready, h.Name)
		}
	}
	if len(ready) == 0 {
		stop.ForDeveloper = fmt.Sprintf("the model called the tool %q, which this agent does not have, and no tool like it "+
			"was found; the run was stopped instead of letting the model guess again.", name)
		return "", stop
	}
	r.log.Warn("the model called a tool that does not exist; the closest tools were loaded and the step repeated once",
		"tool", name, "loaded", ready)
	return fmt.Sprintf("%sthere is no tool named %q. These tools are ready now: %s. Use one if it fits; otherwise answer "+
		"without a tool.", toolNoteStart, name, strings.Join(ready, ", ")), nil
}

// toolNamed finds a tool by its exact name, or by a service tool's own name when only one service has it.
func (r *run) toolNamed(name string) (string, bool) {
	if _, ok := r.spec.tools[name]; ok {
		return name, true
	}
	found := ""
	for full, t := range r.spec.tools {
		if t.server != "" && t.original == name {
			if found != "" {
				return "", false
			}
			found = full
		}
	}
	return found, found != ""
}

// waitForLimit waits out a short limit of the AI service within the run's time; false when waiting cannot help.
func (r *run) waitForLimit(ctx context.Context, err error, reserve time.Duration) bool {
	e, ok := models.AsError(err)
	if !ok || e.Code != models.CodeRateLimited || e.RetryAfter <= 0 || e.RetryAfter > mostWait {
		return false
	}
	wait := e.RetryAfter + time.Second
	if r.clock.left() < wait+reserve {
		return false
	}
	developer := e.ForDeveloper
	if developer == "" {
		developer = e.Error()
	}
	developer = fmt.Sprintf("%s The agent waits %s and carries on.", developer, wait.Round(time.Second))
	r.log.Warn("waiting for the AI service's limit", "wait", wait.Round(time.Second), "for_developer", developer)
	if !r.toldWaiting {
		r.toldWaiting = true
		if r.crew.narrow() {
			r.log.Info("the AI service is busy, so one crew agent fewer works at once from now on")
		}
		_ = r.emit(ctx, &agentosv1.AgentEvent{Event: &agentosv1.AgentEvent_Progress{Progress: &agentosv1.Progress{
			Kind: agentosv1.ProgressKind_PROGRESS_KIND_WAITING, RunId: r.id, ParentRunId: r.parentID, ForDeveloper: developer,
			Message: fmt.Sprintf("The AI service this app uses is busy, so I'm pausing for %s. "+
				"I'll carry on by myself; you don't need to do anything.", models.About(wait)),
		}}})
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
