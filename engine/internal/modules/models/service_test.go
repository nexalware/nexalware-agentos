package models

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"iter"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

type fake struct {
	name   string
	err    error
	delay  time.Duration
	pieces []string
	mu     sync.Mutex
	calls  []string
	limits []*int
	closed bool
}

func (f *fake) Name() string { return f.name }

func (f *fake) Complete(ctx context.Context, req Request) (Completion, error) {
	f.record(req)
	if err := f.wait(ctx); err != nil {
		return Completion{}, err
	}
	if f.err != nil {
		return Completion{}, f.err
	}
	return Completion{Text: strings.Join(f.pieces, ""), FinishReason: FinishStop, Usage: Usage{InputTokens: 3, OutputTokens: 2}}, nil
}

func (f *fake) Stream(ctx context.Context, req Request) iter.Seq2[Event, error] {
	return func(yield func(Event, error) bool) {
		f.record(req)
		defer func() { f.mu.Lock(); f.closed = true; f.mu.Unlock() }()
		if err := f.wait(ctx); err != nil {
			yield(Event{}, err)
			return
		}
		if f.err != nil && len(f.pieces) == 0 {
			yield(Event{}, f.err)
			return
		}
		for _, p := range f.pieces {
			if err := f.wait(ctx); err != nil {
				yield(Event{}, err)
				return
			}
			if !yield(Event{Text: p}, nil) {
				return
			}
		}
		if f.err != nil {
			yield(Event{}, f.err)
			return
		}
		yield(Event{End: &Completion{FinishReason: FinishStop, Usage: Usage{InputTokens: 3, OutputTokens: int64(len(f.pieces))}}}, nil)
	}
}

func (f *fake) record(req Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, req.Model)
	f.limits = append(f.limits, req.MaxTokens)
}

func (f *fake) wait(ctx context.Context) error {
	if f.delay == 0 {
		return nil
	}
	select {
	case <-time.After(f.delay):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (f *fake) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

type harness struct {
	service *Service
	health  *Health
	logs    *bytes.Buffer
}

func newHarness(t *testing.T, catalog *Catalog, providers []Provider, attemptTimeout time.Duration) *harness {
	t.Helper()
	logs := &bytes.Buffer{}
	log := slog.New(slog.NewJSONHandler(logs, nil))
	health := NewHealth(3, 30*time.Second, nil, log)
	router := NewRouter(providers, catalog, nil, log)
	runner := NewRunner(health, 2*time.Second, attemptTimeout, log)
	return &harness{service: NewService(router, runner, time.Second, log), health: health, logs: logs}
}

func (h *harness) usage() []map[string]any {
	var records []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(h.logs.String()), "\n") {
		var r map[string]any
		if json.Unmarshal([]byte(line), &r) == nil && r["msg"] == "usage" {
			records = append(records, r)
		}
	}
	return records
}

func testCatalog() *Catalog {
	no := false
	return &Catalog{Chat: []ChatModel{
		{Model: "alpha/top", Tier: TierFrontier, ContextWindow: 100_000, Inputs: []string{"text", "image"}, MinImageSide: 1},
		{Model: "beta/top", Tier: TierFrontier, ContextWindow: 100_000, Inputs: []string{"text"}, MinImageSide: 1},
		{Model: "beta/std", Tier: TierStandard, ContextWindow: 100_000, Inputs: []string{"text"}, MinImageSide: 1,
			MaxOutputTokens: 1_000, StopSequences: &no},
		{Model: "gamma/std", Tier: TierStandard, ContextWindow: 100_000, Inputs: []string{"text", "image"}, MinImageSide: 32},
		{Model: "gamma/tiny", Tier: TierSmall, ContextWindow: 4_096, Inputs: []string{"text"}, MinImageSide: 1},
	}}
}

func providers(list ...Provider) []Provider {
	return list
}

var down = providerError(CodeUnavailable, "", "provider is unavailable", 0, nil)

func TestAliasPicksFirstModelOfTier(t *testing.T) {
	a, b, g := &fake{name: "alpha", pieces: []string{"a"}}, &fake{name: "beta", pieces: []string{"b"}}, &fake{name: "gamma", pieces: []string{"g"}}
	h := newHarness(t, testCatalog(), providers(a, b, g), 0)

	res, err := h.service.Chat(context.Background(), ChatInput{Model: "nexalware/standard", Messages: userSays("hi")})

	if err != nil || res.Model != "beta/std" || res.Fallback || res.Downgraded {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}

func TestSameTierFallbackAndNoSilentDowngrade(t *testing.T) {
	a := &fake{name: "alpha", err: down}
	b := &fake{name: "beta", err: down}
	g := &fake{name: "gamma", pieces: []string{"g"}}
	h := newHarness(t, testCatalog(), providers(a, b, g), 0)

	_, err := h.service.Chat(context.Background(), ChatInput{Model: "alpha/top", Messages: userSays("hi")})
	assertCode(t, err, CodeUnavailable)
	if g.callCount() != 0 {
		t.Error("a lower tier answered without permission")
	}

	res, err := h.service.Chat(context.Background(), ChatInput{Model: "nexalware/frontier", Messages: userSays("hi"), AllowDowngrade: true})
	if err != nil || res.Model != "gamma/std" || !res.Fallback || !res.Downgraded {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}

func TestFallbackGetsTheWholeConversation(t *testing.T) {
	b := &fake{name: "beta", err: down}
	g := &fake{name: "gamma", pieces: []string{"ok"}}
	var seen []Message
	h := newHarness(t, testCatalog(), providers(&capture{fake: g, seen: &seen}, b), 0)
	conversation := []Message{
		{Role: RoleSystem, Parts: []Part{{Text: "Be brief."}}},
		{Role: RoleUser, Parts: []Part{{Text: "My order is KX-4471."}}},
		{Role: RoleAssistant, Parts: []Part{{Text: "Noted."}}},
		{Role: RoleUser, Parts: []Part{{Text: "What is my order?"}}},
	}

	if _, err := h.service.Chat(context.Background(), ChatInput{Model: "nexalware/standard", Messages: conversation}); err != nil {
		t.Fatal(err)
	}
	if len(seen) != len(conversation) {
		t.Fatalf("fallback saw %d messages, want %d", len(seen), len(conversation))
	}
}

func TestAbilitiesFilterCandidates(t *testing.T) {
	b, g := &fake{name: "beta", pieces: []string{"b"}}, &fake{name: "gamma", pieces: []string{"g"}}
	h := newHarness(t, testCatalog(), providers(b, g), 0)
	tiny, _ := NewImage("image/png", pngHeader(1, 1))
	big, _ := NewImage("image/png", pngHeader(64, 64))
	withImage := func(img *Image) []Message {
		return []Message{{Role: RoleUser, Parts: []Part{{Text: "What is this?"}, {Image: img}}}}
	}

	res, err := h.service.Chat(context.Background(), ChatInput{Model: "nexalware/standard", Messages: withImage(big)})
	if err != nil || res.Model != "gamma/std" {
		t.Fatalf("image request: res=%+v err=%v", res, err)
	}
	_, err = h.service.Chat(context.Background(), ChatInput{Model: "gamma/std", Messages: withImage(tiny)})
	assertCode(t, err, CodeInvalidRequest)
	_, err = h.service.Chat(context.Background(), ChatInput{Model: "beta/std", Messages: userSays("hi"), Stop: []string{"5"}})
	assertCode(t, err, CodeInvalidRequest)
	tooLong := 5_000
	_, err = h.service.Chat(context.Background(), ChatInput{Model: "beta/std", Messages: userSays("hi"), MaxTokens: &tooLong})
	assertCode(t, err, CodeInvalidRequest)
	res, err = h.service.Chat(context.Background(), ChatInput{Model: "nexalware/standard", Messages: userSays("hi"), Stop: []string{"5"}})
	if err != nil || res.Model != "gamma/std" {
		t.Fatalf("stop request: res=%+v err=%v", res, err)
	}
}

func TestExplicitFallbacksAndRouteErrors(t *testing.T) {
	b := &fake{name: "beta", err: down}
	g := &fake{name: "gamma", pieces: []string{"g"}}
	h := newHarness(t, testCatalog(), providers(b, g), 0)

	res, err := h.service.Chat(context.Background(), ChatInput{Model: "beta/top", Messages: userSays("hi"), Fallbacks: []string{"gamma/tiny"}})
	if err != nil || res.Model != "gamma/tiny" || !res.Downgraded {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	_, err = h.service.Chat(context.Background(), ChatInput{Model: "beta/top", Messages: userSays("hi"), Fallbacks: []string{}})
	assertCode(t, err, CodeUnavailable)
	_, err = h.service.Chat(context.Background(), ChatInput{Model: "nexalware/genius", Messages: userSays("hi")})
	assertCode(t, err, CodeModelNotFound)
	_, err = h.service.Chat(context.Background(), ChatInput{Model: "nobody/x", Messages: userSays("hi")})
	assertCode(t, err, CodeModelNotFound)
	if !strings.Contains(h.logs.String(), "the request turned fallback off") {
		t.Error("the reason for having no fallback was not logged")
	}
}

func TestRejectedRequestIsNotRetried(t *testing.T) {
	b := &fake{name: "beta", err: providerError(CodeRejected, "beta", "provider rejected the request", 0, nil)}
	g := &fake{name: "gamma", pieces: []string{"g"}}
	h := newHarness(t, testCatalog(), providers(b, g), 0)

	_, err := h.service.Chat(context.Background(), ChatInput{Model: "nexalware/standard", Messages: userSays("hi")})

	assertCode(t, err, CodeRejected)
	if g.callCount() != 0 {
		t.Error("a rejected request was sent to another provider")
	}
}

func TestTooLargeForOneProviderFallsBackAndLogsWhy(t *testing.T) {
	tooLarge := statusError("beta", http.StatusRequestEntityTooLarge, 0)
	tooLarge.Detail = "Request too large: tokens per minute limit 8000, requested 15206"
	b := &fake{name: "beta", err: tooLarge}
	g := &fake{name: "gamma", pieces: []string{"g"}}
	h := newHarness(t, testCatalog(), providers(b, g), 0)

	res, err := h.service.Chat(context.Background(), ChatInput{Model: "nexalware/standard", Messages: userSays("hi")})

	if err != nil || res.Model != "gamma/std" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if !strings.Contains(h.logs.String(), `"provider_reason":"Request too large: tokens per minute limit 8000, requested 15206"`) {
		t.Errorf("the provider's reason was not logged: %s", h.logs.String())
	}
	if h.health.SkipReason("beta", "beta/std") != "" {
		t.Error("a request that was too large paused the provider for everyone")
	}
}

func TestHangingProviderLeavesTimeForFallback(t *testing.T) {
	b := &fake{name: "beta", delay: 5 * time.Second}
	g := &fake{name: "gamma", pieces: []string{"g"}}
	h := newHarness(t, testCatalog(), providers(b, g), 100*time.Millisecond)

	started := time.Now()
	res, err := h.service.Chat(context.Background(), ChatInput{Model: "nexalware/standard", Messages: userSays("hi")})

	if err != nil || res.Model != "gamma/std" || time.Since(started) > time.Second {
		t.Fatalf("res=%+v err=%v after %v", res, err, time.Since(started))
	}
	if outcome := h.usage()[0]["outcome"]; outcome != string(CodeTimeout) {
		t.Errorf("first attempt outcome = %v", outcome)
	}
}

func TestStreamFallsBackOnlyBeforeFirstText(t *testing.T) {
	b := &fake{name: "beta", err: down}
	g := &fake{name: "gamma", pieces: []string{"Hel", "lo"}}
	h := newHarness(t, testCatalog(), providers(b, g), 0)

	st, err := h.service.Stream(context.Background(), ChatInput{Model: "nexalware/standard", Messages: userSays("hi")})
	if err != nil || st.Model != "gamma/std" || !st.Fallback {
		t.Fatalf("st=%+v err=%v", st, err)
	}
	var text strings.Builder
	var end *Completion
	for event, err := range st.Events() {
		if err != nil {
			t.Fatal(err)
		}
		text.WriteString(event.Text)
		end = cmpOr(event.End, end)
	}
	if text.String() != "Hello" || end == nil {
		t.Fatalf("text=%q end=%v", text.String(), end)
	}

	broken := &fake{name: "beta", pieces: []string{"Half an ans"}, err: down}
	h = newHarness(t, testCatalog(), providers(broken, g), 0)
	st, err = h.service.Stream(context.Background(), ChatInput{Model: "nexalware/standard", Messages: userSays("hi")})
	if err != nil || st.Model != "beta/std" {
		t.Fatalf("st=%+v err=%v", st, err)
	}
	var streamErr error
	for _, err := range st.Events() {
		streamErr = cmpOr(err, streamErr)
	}
	assertCode(t, streamErr, CodeUnavailable)
	if g.callCount() != 1 {
		t.Error("a second model started after text had been sent")
	}
}

func TestClosingAStreamStopsTheProviderAndRecordsCancelled(t *testing.T) {
	b := &fake{name: "beta", pieces: []string{"a", "b", "c", "d"}, delay: 10 * time.Millisecond}
	h := newHarness(t, testCatalog(), providers(b), 0)

	st, err := h.service.Stream(context.Background(), ChatInput{Model: "beta/std", Messages: userSays("hi")})
	if err != nil {
		t.Fatal(err)
	}
	for range st.Events() {
		break
	}

	b.mu.Lock()
	closed := b.closed
	b.mu.Unlock()
	records := h.usage()
	if !closed || records[len(records)-1]["outcome"] != "cancelled" {
		t.Fatalf("closed=%v records=%v", closed, records)
	}
}

func TestStreamLongerThanLimitIsCut(t *testing.T) {
	b := &fake{name: "beta", pieces: []string{"a", "b", "c", "d", "e"}, delay: 300 * time.Millisecond}
	h := newHarness(t, testCatalog(), providers(b), 0)

	st, err := h.service.Stream(context.Background(), ChatInput{Model: "beta/std", Messages: userSays("hi")})
	if err != nil {
		t.Fatal(err)
	}
	var streamErr error
	for _, err := range st.Events() {
		streamErr = cmpOr(err, streamErr)
	}
	assertCode(t, streamErr, CodeTimeout)
}

func TestCircuitOpensProbesAndCloses(t *testing.T) {
	now := time.Unix(0, 0)
	h := NewHealth(3, 30*time.Second, func() time.Time { return now }, slog.New(slog.DiscardHandler))
	fail := func(e *Error) { h.RecordFailure("groq", "groq/m", e) }

	fail(down)
	fail(down)
	if h.SkipReason("groq", "groq/m") != "" {
		t.Fatal("opened before the threshold")
	}
	fail(down)
	if h.SkipReason("groq", "groq/other") != SkipCircuitOpen {
		t.Fatal("not open after the threshold")
	}
	now = now.Add(30 * time.Second)
	if h.SkipReason("groq", "groq/m") != "" || h.SkipReason("groq", "groq/m") != SkipCircuitOpen {
		t.Fatal("expected exactly one probe")
	}
	h.RecordSuccess("groq")
	if h.SkipReason("groq", "groq/m") != "" {
		t.Fatal("success did not close the circuit")
	}

	for range 5 {
		fail(providerError(CodeUpstreamNotFound, "groq", "gone", 0, nil))
	}
	if h.SkipReason("groq", "groq/m") != "" {
		t.Fatal("a model-specific fault opened the provider circuit")
	}
	fail(providerError(CodeRateLimited, "groq", "slow down", 10*time.Second, nil))
	if h.SkipReason("groq", "groq/m") != SkipRateLimited || h.SkipReason("groq", "groq/other") != "" {
		t.Fatal("a rate limit must pause only the limited model")
	}
}

func TestBuiltinCatalogAndValidation(t *testing.T) {
	c, err := BuiltinCatalog()
	if err != nil || len(c.Chat) == 0 {
		t.Fatalf("builtin catalog: %v", err)
	}
	bad := map[string]string{
		"duplicate":  "[[chat]]\nmodel=\"a/b\"\ntier=\"small\"\ncontext_window=10\n[[chat]]\nmodel=\"a/b\"\ntier=\"small\"\ncontext_window=10\n",
		"reserved":   "[[chat]]\nmodel=\"nexalware/x\"\ntier=\"small\"\ncontext_window=10\n",
		"tier":       "[[chat]]\nmodel=\"a/b\"\ntier=\"genius\"\ncontext_window=10\n",
		"unknown":    "[[chat]]\nmodel=\"a/b\"\ntier=\"small\"\ncontext_window=10\nprice=1\n",
		"contradict": "[[chat]]\nmodel=\"a/b\"\ntier=\"small\"\ncontext_window=10\n[[chat]]\nmodel=\"a/b\"\ntier=\"standard\"\ncontext_window=99\n",
	}
	for name, toml := range bad {
		if _, err := LoadCatalog([]byte(toml)); err == nil {
			t.Errorf("%s: invalid catalog accepted", name)
		}
	}
}

func TestImagesAreCheckedBySignatureAndSize(t *testing.T) {
	img, err := NewImage("image/png", pngHeader(640, 480))
	if err != nil || img.Width != 640 || img.Height != 480 {
		t.Fatalf("img=%+v err=%v", img, err)
	}
	gif := append([]byte("GIF89a"), 0x2C, 0x01, 0xC8, 0x00)
	if img, _ := NewImage("image/gif", gif); img.Width != 300 || img.Height != 200 {
		t.Errorf("gif size = %dx%d", img.Width, img.Height)
	}
	jpeg := append([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x04, 0x00, 0x00}, 0xFF, 0xC0, 0x00, 0x11, 0x08, 0x02, 0xD0, 0x05, 0x00)
	if img, _ := NewImage("image/jpeg", jpeg); img.Width != 1280 || img.Height != 720 {
		t.Errorf("jpeg size = %dx%d", img.Width, img.Height)
	}
	for _, tc := range []struct {
		media string
		data  []byte
	}{
		{"image/jpeg", pngHeader(1, 1)},
		{"image/bmp", []byte("BM")},
		{"image/png", append(pngHeader(1, 1), make([]byte, MaxImageBytes)...)},
	} {
		if _, err := NewImage(tc.media, tc.data); err == nil {
			t.Errorf("%s accepted", tc.media)
		}
	}
}

type capture struct {
	*fake
	seen *[]Message
}

func (c *capture) Complete(ctx context.Context, req Request) (Completion, error) {
	*c.seen = req.Messages
	return c.fake.Complete(ctx, req)
}

func cmpOr[T comparable](a, b T) T {
	var zero T
	if a != zero {
		return a
	}
	return b
}

func TestAModelTheProviderNoLongerOffersIsSkippedForAWhile(t *testing.T) {
	gone := statusError("alpha", http.StatusNotFound, 0)
	a := &fake{name: "alpha", err: gone}
	b := &fake{name: "beta", pieces: []string{"b"}}
	h := newHarness(t, testCatalog(), providers(a, b), 0)

	for range 3 {
		res, err := h.service.Chat(context.Background(), ChatInput{Model: "nexalware/frontier", Messages: userSays("hi")})
		if err != nil || res.Model != "beta/top" {
			t.Fatalf("res=%+v err=%v", res, err)
		}
	}
	if a.callCount() != 1 {
		t.Errorf("the removed model was called %d times, want 1", a.callCount())
	}
	if n := strings.Count(h.logs.String(), "nexalware agentos models check"); n != 1 {
		t.Errorf("warned %d times, want once:\n%s", n, h.logs.String())
	}
	_, err := h.service.Chat(context.Background(), ChatInput{Model: "alpha/top", Messages: userSays("hi"), Fallbacks: []string{}})
	assertCode(t, err, CodeUpstreamNotFound)
	if e, _ := AsError(err); !strings.Contains(e.Message, "models check") || a.callCount() != 1 {
		t.Errorf("err = %v, calls = %d", err, a.callCount())
	}

	h.health.Release("alpha/top")
	a.err = nil
	a.pieces = []string{"a"}
	if res, err := h.service.Chat(context.Background(), ChatInput{Model: "nexalware/frontier", Messages: userSays("hi")}); err != nil || res.Model != "alpha/top" {
		t.Fatalf("after a download: res=%+v err=%v", res, err)
	}
}

func TestOnlyAMissingModelIsRemembered(t *testing.T) {
	now := time.Unix(0, 0)
	h := NewHealth(3, 30*time.Second, func() time.Time { return now }, slog.New(slog.DiscardHandler))
	h.RecordFailure("groq", "groq/m", statusError("groq", http.StatusNotFound, 0))
	if h.SkipReason("groq", "groq/m") != SkipNotOffered || h.SkipReason("groq", "groq/other") != "" {
		t.Fatal("a missing model must skip only that model")
	}
	if wait := h.Wait("groq", "groq/m"); wait != notOfferedFor {
		t.Errorf("wait = %s", wait)
	}
	now = now.Add(notOfferedFor)
	if h.SkipReason("groq", "groq/m") != "" {
		t.Fatal("the model was not tried again after a while")
	}
	h.RecordFailure("driver", "driver/m", providerError(CodeUpstreamNotFound, "driver", "driver does not offer this call", 0, nil))
	if h.SkipReason("driver", "driver/m") != "" {
		t.Fatal("a call the driver lacks is not a missing model")
	}
	for i := range maxPausedModels + 10 {
		h.RecordFailure("groq", fmt.Sprintf("groq/made-up-%d", i), statusError("groq", http.StatusNotFound, 0))
	}
	if len(h.missing) > maxPausedModels {
		t.Errorf("remembered %d models, more than %d", len(h.missing), maxPausedModels)
	}
}

func TestLongRepliesAskForWhatTheModelCanWrite(t *testing.T) {
	b := &fake{name: "beta", pieces: []string{"b"}}
	h := newHarness(t, testCatalog(), providers(b), 0)
	asked := 300

	for _, in := range []ChatInput{
		{Model: "beta/std", Messages: userSays("hi"), LongReplies: true},
		{Model: "beta/top", Messages: userSays("hi"), LongReplies: true},
		{Model: "beta/std", Messages: userSays("hi")},
		{Model: "beta/std", Messages: userSays("hi"), LongReplies: true, MaxTokens: &asked},
	} {
		if _, err := h.service.Chat(context.Background(), in); err != nil {
			t.Fatal(err)
		}
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	var got []string
	for _, limit := range b.limits {
		if limit == nil {
			got = append(got, "default")
		} else {
			got = append(got, fmt.Sprint(*limit))
		}
	}
	if strings.Join(got, ",") != "1000,default,default,300" {
		t.Fatalf("asked for %v", got)
	}
}
