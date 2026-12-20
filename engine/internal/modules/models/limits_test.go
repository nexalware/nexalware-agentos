package models

import (
	"strings"
	"testing"
	"time"
)

func TestPlanLimitsAreExplainedInPlainWords(t *testing.T) {
	cases := []struct {
		detail, code, person string
		wait                 time.Duration
		says, without        []string
	}{
		{
			detail: "Rate limit reached for model `openai/gpt-oss-120b` in organization `org_example` service tier `on_demand` on tokens per minute (TPM): Limit 8000, Used 7682, Requested 6657. Please try again in 47.5425s. Need more tokens? Upgrade to Dev Tier",
			code:   string(CodeRateLimited), wait: 47542500 * time.Microsecond,
			person:  "The AI service this app uses is busy right now, so I had to stop. Please try again in about a minute.",
			says:    []string{"m allows 8,000 tokens a minute on your groq plan", "used up; it is free again in 48s"},
			without: []string{"org_example", "Dev Tier"},
		},
		{
			detail:  "Request too large for model `qwen/qwen3.8-27b` in organization `org_example` on input tokens per minute (ITPM): Limit 7000, Requested 8596, please reduce your message size and try again.",
			code:    string(CodeRejected),
			person:  TooBigForPerson,
			says:    []string{"this request needs 8,596 input tokens", "allows 7,000 input tokens a minute", "waiting will not help"},
			without: []string{"org_example"},
		},
		{
			detail: "Rate limit reached on requests per day (RPD): Limit 1000, Used 1000, Requested 1.",
			code:   string(CodeRateLimited),
			person: "The AI service this app uses has reached its limit for today, so I had to stop. Please try again later, and let the app's team know if it keeps happening.",
			says:   []string{"allows 1,000 requests a day"},
		},
	}
	for _, c := range cases {
		e := providerError(CodeRateLimited, "groq", "provider rate limit reached", 0, nil)
		e.Detail = c.detail
		explainPlanLimit(e, "groq/m")
		if e.Error() != c.person {
			t.Fatalf("the person must be told why and what to do next, got %q", e.Error())
		}
		if strings.Contains(e.ForDeveloper, "groq/m") {
			t.Fatalf("the model is named with its provider twice: %q", e.ForDeveloper)
		}
		if string(e.Code) != c.code || e.RetryAfter != c.wait || !e.PlanLimit || !e.Retryable {
			t.Fatalf("%q: code %s, wait %s, plan limit %v, retryable %v", c.detail, e.Code, e.RetryAfter, e.PlanLimit, e.Retryable)
		}
		for _, want := range c.says {
			if !strings.Contains(e.ForDeveloper, want) {
				t.Fatalf("%q must tell the developer %q, got %q", c.detail, want, e.ForDeveloper)
			}
		}
		for _, secret := range c.without {
			if strings.Contains(e.Error()+e.ForDeveloper, secret) {
				t.Fatalf("the messages must not repeat %q from the provider: %q", secret, e.ForDeveloper)
			}
		}
	}
}

func TestOtherErrorsKeepTheirMessage(t *testing.T) {
	e := providerError(CodeRejected, "groq", "provider rejected the request", 0, nil)
	e.Detail = "attempted to call tool 'list_deployments' which was not in request.tools"
	explainPlanLimit(e, "groq/m")
	if e.Message != "provider rejected the request" || e.PlanLimit || e.ForDeveloper != "" {
		t.Fatalf("got %q", e.Message)
	}
}
