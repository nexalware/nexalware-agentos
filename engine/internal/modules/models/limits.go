package models

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	limitUnit    = regexp.MustCompile(`(?i)\b(input tokens|output tokens|tokens|requests)\s+per\s+(minute|min|day|hour)\b`)
	limitAllowed = regexp.MustCompile(`(?i)\blimit:?\s*([\d,]+)`)
	limitAsked   = regexp.MustCompile(`(?i)\brequested:?\s*([\d,]+)`)
	limitWait    = regexp.MustCompile(`(?i)try again in\s+((?:[\d.]+h)?(?:[\d.]+m(?:s\b)?)?(?:[\d.]+s)?)`)
)

// planLimit is a provider's per-account limit read from its error reply.
type planLimit struct {
	unit    string
	period  string
	allowed int
	asked   int
	wait    time.Duration
}

// readPlanLimit finds a plan limit in a provider's error reply.
func readPlanLimit(detail string) (planLimit, bool) {
	unit := limitUnit.FindStringSubmatch(detail)
	allowed := limitAllowed.FindStringSubmatch(detail)
	if unit == nil || allowed == nil {
		return planLimit{}, false
	}
	l := planLimit{unit: strings.ToLower(unit[1]), period: "a minute", allowed: number(allowed[1])}
	switch strings.ToLower(unit[2]) {
	case "day":
		l.period = "a day"
	case "hour":
		l.period = "an hour"
	}
	if asked := limitAsked.FindStringSubmatch(detail); asked != nil {
		l.asked = number(asked[1])
	}
	if wait := limitWait.FindStringSubmatch(detail); wait != nil && wait[1] != "" {
		l.wait, _ = time.ParseDuration(wait[1])
	}
	return l, l.allowed > 0
}

// number reads a whole number that may contain thousands commas.
func number(text string) int {
	n, _ := strconv.Atoi(strings.ReplaceAll(text, ",", ""))
	return n
}

// Thousands writes n with thousands commas.
func Thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// explainPlanLimit says in plain words why a plan limit stopped the call: for the person, and in detail for the developer.
func explainPlanLimit(e *Error, model string) {
	if e == nil || (e.Code != CodeRateLimited && e.Code != CodeRejected) {
		return
	}
	l, ok := readPlanLimit(e.Detail)
	if !ok {
		return
	}
	if e.RetryAfter == 0 && l.wait > 0 {
		e.RetryAfter = min(l.wait, maxRetryAfter)
	}
	e.PlanLimit = true
	allows := fmt.Sprintf("%s allows %s %s %s on your %s plan", strings.TrimPrefix(model, e.Provider+"/"),
		Thousands(l.allowed), l.unit, l.period, e.Provider)
	if l.asked > l.allowed {
		e.Code, e.Retryable, e.RetryAfter = CodeRejected, true, 0
		e.PlanAllowed, e.PlanAsked = l.allowed, l.asked
		e.Message = TooBigForPerson
		e.ForDeveloper = fmt.Sprintf("%s: this request needs %s %s, but %s, so waiting will not help. "+
			"Choose a higher %s plan or a model with a higher limit.", e.Provider, Thousands(l.asked), l.unit, allows, e.Provider)
		return
	}
	e.Message = busyForPerson(l.period, e.RetryAfter)
	e.ForDeveloper = fmt.Sprintf("%s: %s and that is used up", e.Provider, allows)
	if e.RetryAfter > 0 {
		e.ForDeveloper += fmt.Sprintf("; it is free again in %s", e.RetryAfter.Round(time.Second))
	}
	e.ForDeveloper += fmt.Sprintf(". A higher %s plan or a model with a higher limit avoids this wait.", e.Provider)
}

// TooBigForPerson tells the person a task needs more than the app's AI plan takes at once, and what to do.
const TooBigForPerson = "This task needs more than the AI plan of this app can take at once, so I had to stop. " +
	"Please let the app's team know."

// busyForPerson tells the person the AI service is busy, and when to try again.
func busyForPerson(period string, wait time.Duration) string {
	if period == "a day" {
		return "The AI service this app uses has reached its limit for today, so I had to stop. " +
			"Please try again later, and let the app's team know if it keeps happening."
	}
	return "The AI service this app uses is busy right now, so I had to stop. Please try again in " + about(wait) + "."
}

// about writes a wait the way a person would say it.
func about(wait time.Duration) string {
	minutes := int(math.Ceil(wait.Minutes()))
	if minutes <= 1 {
		return "about a minute"
	}
	return fmt.Sprintf("about %d minutes", minutes)
}

// About writes a wait the way a person would say it, in seconds below a minute.
func About(wait time.Duration) string {
	if wait < 55*time.Second {
		return fmt.Sprintf("about %d seconds", int(math.Ceil(wait.Seconds()/5))*5)
	}
	return about(wait)
}

// noCreditFor is how long a model is skipped after its provider said the account has no money left.
const noCreditFor = 10 * time.Minute

// outOfCredit matches the words providers use when an account has no money left.
var outOfCredit = regexp.MustCompile(`(?i)credit balance is too low|insufficient[_ ](quota|credits?|balance|funds)|exceeded your current quota|purchase credits|payment required`)

// explainNoCredit turns a refusal for lack of money into one that moves on to the next provider, and skips this model for a while.
func explainNoCredit(e *Error) {
	if e == nil || e.ForDeveloper != "" || e.PlanLimit || !outOfCredit.MatchString(e.Detail) {
		return
	}
	e.Code, e.Retryable, e.TripsCircuit, e.RetryAfter, e.SkipModelFor = CodeAuthFailed, true, false, 0, noCreditFor
	e.Message = "I can't reach the AI service this app uses right now, so I had to stop. Please let the app's team know."
	e.ForDeveloper = fmt.Sprintf("your %s account has no credit left; add credit on its billing page, or remove its key from .env: %s",
		e.Provider, e.Detail)
}

// RefusedForPerson tells the person the AI service refused a request, and what to do.
const RefusedForPerson = "Something went wrong on the side of the AI service this app uses, so I had to stop. " +
	"Please try again; if it keeps happening, let the app's team know."

// explainRefusal gives a refusal the plan limits did not explain plain words for the person and the provider's reason for the developer.
func explainRefusal(e *Error, model string) {
	if e == nil || e.ForDeveloper != "" {
		return
	}
	switch e.Code {
	case CodeRejected:
		e.Message = RefusedForPerson
		e.ForDeveloper = fmt.Sprintf("%s refused the request to %s", e.Provider, model)
	case CodeAuthFailed:
		e.Message = "I can't reach the AI service this app uses right now, so I had to stop. Please let the app's team know."
		e.ForDeveloper = fmt.Sprintf("%s refused the key for %s; check the key in .env and that the plan includes this model",
			e.Provider, model)
	default:
		return
	}
	if e.Detail != "" {
		e.ForDeveloper += ": " + e.Detail
	}
}
