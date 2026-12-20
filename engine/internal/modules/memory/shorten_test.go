package memory

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
)

func longThread(turns, resultBytes int) ([]models.Message, []int64) {
	var all []models.Message
	var ids []int64
	for range turns {
		turn := turnWithTool("Weather?")
		turn[2].Parts = []models.Part{{Text: strings.Repeat("ọjọ́ ", resultBytes/9)}}
		for _, m := range turn {
			all, ids = append(all, m), append(ids, int64(len(ids)+1)*10)
		}
	}
	return all, ids
}

const roomy = 500_000

func TestShortChatsAreSentInFull(t *testing.T) {
	history, ids := longThread(5, 6_000)
	got, upTo, count := Shorten(history, ids, 0, roomy, true)
	if upTo != 0 || count != 0 {
		t.Fatalf("shortened %d results up to %d", count, upTo)
	}
	for i := range got {
		if got[i].Text() != history[i].Text() {
			t.Fatalf("message %d changed", i)
		}
	}
}

func TestOnlyOldResultsOfALongChatAreShortened(t *testing.T) {
	history, ids := longThread(12, 9_000)
	got, upTo, count := Shorten(history, ids, 0, roomy, false)
	if upTo != ids[35] || count != 9 {
		t.Fatalf("shortened %d results up to %d", count, upTo)
	}
	for i := range got {
		old := history[i].Role == models.RoleTool && i < 36
		if changed := got[i].Text() != history[i].Text(); changed != old {
			t.Fatalf("message %d: changed = %v", i, changed)
		}
		if old && (!strings.Contains(got[i].Text(), "read_old_result with id") || !utf8.ValidString(got[i].Text()) || got[i].ToolCallID != "c1") {
			t.Fatalf("message %d = %q", i, got[i].Text())
		}
	}
	if len(history[2].Text()) < 5_000 {
		t.Fatal("the history itself must not change")
	}
}

func TestShorteningWaitsUntilItPays(t *testing.T) {
	history, ids := longThread(8, 9_000)
	for name, c := range map[string]struct {
		budget int64
		rested bool
		want   int64
	}{
		"not worth reading the rest again": {roomy, false, 0},
		"after a break it costs nothing":   {roomy, true, ids[19]},
		"before whole turns would be lost": {18_000, false, ids[19]},
	} {
		if _, upTo, _ := Shorten(history, ids, 0, c.budget, c.rested); upTo != c.want {
			t.Errorf("%s: up to %d, want %d", name, upTo, c.want)
		}
	}
}

func TestWhatWasShortenedStaysTheSameWords(t *testing.T) {
	history, ids := longThread(12, 9_000)
	before, first, _ := Shorten(history, ids, 0, roomy, false)
	more, moreIDs := longThread(14, 9_000)
	after, same, _ := Shorten(more, moreIDs, first, roomy, false)
	if same != first {
		t.Fatalf("two more turns moved it from %d to %d", first, same)
	}
	for i := range before {
		if before[i].Text() != after[i].Text() {
			t.Fatalf("message %d changed, which loses the provider's cache", i)
		}
	}
	longer, longerIDs := longThread(24, 9_000)
	if _, moved, count := Shorten(longer, longerIDs, first, roomy, false); moved != longerIDs[83] || count != 21 {
		t.Fatalf("after many turns: up to %d, %d results", moved, count)
	}
}

func TestAThreadRestsAfterABreak(t *testing.T) {
	for name, s := range stores(t, 1000) {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			if rested, err := s.Rested(ctx, "a", "none"); err != nil || rested {
				t.Fatalf("an empty thread: %v, err %v", rested, err)
			}
			if err := s.Append(ctx, "a", "t", turnWithTool("q")); err != nil {
				t.Fatal(err)
			}
			if rested, err := s.Rested(ctx, "a", "t"); err != nil || rested {
				t.Fatalf("a new thread: %v, err %v", rested, err)
			}
			if _, err := s.db.SQL.Exec(`UPDATE agentos_memory SET created_ms = created_ms - 660000`); err != nil {
				t.Fatal(err)
			}
			if rested, err := s.Rested(ctx, "a", "t"); err != nil || !rested {
				t.Fatalf("after 11 minutes: %v, err %v", rested, err)
			}
		})
	}
}

func TestOldResultsAreKeptInFullAndForgottenWithTheThread(t *testing.T) {
	for name, s := range stores(t, 1000) {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			history, _ := longThread(1, 9_000)
			if err := s.Append(ctx, "a", "t", history); err != nil {
				t.Fatal(err)
			}
			_, ids, err := s.Load(ctx, "a", "t")
			if err != nil || len(ids) != 4 {
				t.Fatalf("ids = %v, err %v", ids, err)
			}
			if got, found, err := s.Result(ctx, "a", "t", ids[2]); err != nil || !found || got != history[2].Text() {
				t.Fatalf("found %v, err %v", found, err)
			}
			for _, other := range [][2]string{{"b", "t"}, {"a", "other"}} {
				if _, found, _ := s.Result(ctx, other[0], other[1], ids[2]); found {
					t.Fatalf("%v read another conversation's result", other)
				}
			}
			if _, found, _ := s.Result(ctx, "a", "t", ids[0]); found {
				t.Fatal("a person's message is not a result")
			}
			for _, upTo := range []int64{ids[1], ids[2]} {
				if err := s.KeepShortenedUpTo(ctx, "a", "t", upTo); err != nil {
					t.Fatal(err)
				}
				if got, err := s.ShortenedUpTo(ctx, "a", "t"); err != nil || got != upTo {
					t.Fatalf("got %d, err %v", got, err)
				}
			}
			if _, err := s.Forget(ctx, "a", "t"); err != nil {
				t.Fatal(err)
			}
			if got, err := s.ShortenedUpTo(ctx, "a", "t"); err != nil || got != 0 {
				t.Fatalf("after forgetting: %d, err %v", got, err)
			}
		})
	}
}
