package tidy

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func buildEvents(n int) map[string]any {
	info := map[string]any{"type": "build", "name": "bld_9x8y7z", "entrypoint": ".", "path": "/vercel/path0", "step": "build"}
	var events []any
	for i := range n {
		e := map[string]any{
			"created": json.Number(strconv.Itoa(1765000000000 + i)),
			"date":    json.Number(strconv.Itoa(1765000000000 + i)),
			"type":    "stdout",
			"info":    info,
			"text":    fmt.Sprintf("Running build step %d", i),
		}
		switch i % 9 {
		case 1:
			e["text"] = "a | bar and a \\ backslash"
		case 2:
			e["text"] = "two\nlines"
		case 3:
			e["text"] = "123"
		case 4:
			e["text"] = ""
		case 5:
			e["text"] = `"quoted"`
		case 6:
			delete(e, "text")
		case 7:
			e["type"] = "stderr"
			e["level"] = "error"
		case 8:
			e["text"] = "true"
		}
		events = append(events, e)
	}
	return map[string]any{"result": map[string]any{"events": events, "next": nil, "count": json.Number(strconv.Itoa(n))}}
}

var tableHead = regexp.MustCompile(`^\[table (\d+): (\d+) rows;`)

func parse(t *testing.T, text string) any {
	t.Helper()
	lines := strings.Split(text, "\n")
	var head any
	at := 0
	if !tableHead.MatchString(lines[0]) {
		dec := json.NewDecoder(strings.NewReader(lines[0]))
		dec.UseNumber()
		if err := dec.Decode(&head); err != nil {
			t.Fatalf("head %q: %v", lines[0], err)
		}
		at = 1
	} else {
		head = marker(1)
	}
	tables := map[string][]any{}
	for at < len(lines) {
		m := tableHead.FindStringSubmatch(lines[at])
		if m == nil {
			t.Fatalf("line %d is not a table: %q", at, lines[at])
		}
		count, _ := strconv.Atoi(m[2])
		at++
		same := map[string]any{}
		if rest, ok := strings.CutPrefix(lines[at], "same in every row: "); ok {
			dec := json.NewDecoder(strings.NewReader(rest))
			dec.UseNumber()
			if err := dec.Decode(&same); err != nil {
				t.Fatal(err)
			}
			at++
		}
		var columns []string
		for _, c := range split(lines[at]) {
			columns = append(columns, value(t, c).(string))
		}
		at++
		var rows []any
		for range count {
			cells := split(lines[at])
			at++
			row := map[string]any{}
			for k, v := range same {
				row[k] = v
			}
			for i, c := range cells {
				if c != "" {
					row[columns[i]] = value(t, c)
				}
			}
			rows = append(rows, row)
		}
		tables[marker(len(tables)+1)] = rows
	}
	return restore(head, tables)
}

func split(line string) []string {
	var cells []string
	var cur strings.Builder
	for i := 0; i < len(line); i++ {
		switch {
		case line[i] == '\\' && i+1 < len(line):
			cur.WriteByte(line[i])
			cur.WriteByte(line[i+1])
			i++
		case line[i] == '|':
			cells = append(cells, cur.String())
			cur.Reset()
		default:
			cur.WriteByte(line[i])
		}
	}
	return append(cells, cur.String())
}

func value(t *testing.T, c string) any {
	t.Helper()
	if json.Valid([]byte(c)) {
		dec := json.NewDecoder(strings.NewReader(c))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	return strings.NewReplacer(`\\`, `\`, `\|`, "|", `\n`, "\n", `\r`, "\r").Replace(c)
}

func restore(v any, tables map[string][]any) any {
	switch x := v.(type) {
	case string:
		if rows, ok := tables[x]; ok {
			return rows
		}
	case map[string]any:
		for k, val := range x {
			x[k] = restore(val, tables)
		}
	case []any:
		for i, val := range x {
			x[i] = restore(val, tables)
		}
	}
	return v
}

func asJSON(t *testing.T, v any) any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestNothingIsLost(t *testing.T) {
	original := asJSON(t, buildEvents(91))
	pretty, _ := json.MarshalIndent(original, "", "  ")

	tidied := Text(string(pretty))
	if back := parse(t, tidied); !reflect.DeepEqual(back, original) {
		t.Fatalf("the tidied result does not give back the same data:\n%s", tidied)
	}
}

func TestDeploymentEventsShrinkToUnderAThird(t *testing.T) {
	pretty, _ := json.MarshalIndent(asJSON(t, buildEvents(91)), "", "  ")

	tidied := Text(string(pretty))
	if share := float64(len(tidied)) / float64(len(pretty)); share > 0.35 {
		t.Fatalf("tidied to %.0f%% of %d characters; want at most 35%%", 100*share, len(pretty))
	}
	if !strings.Contains(tidied, `same in every row: {"info":{"entrypoint":"."`) {
		t.Fatalf("the shared info must be written once:\n%s", tidied[:min(600, len(tidied))])
	}
}

func TestOtherTextIsLeftAlone(t *testing.T) {
	for _, s := range []string{"plain words", "", "{not json", `{"a":1} trailing`, "[1, 2]  extra"} {
		if got := Text(s); got != s {
			t.Errorf("Text(%q) = %q", s, got)
		}
	}
}

func TestSmallResultsAreLeftExactlyAsTheyAre(t *testing.T) {
	small := `{"item": "tea", "size": "large", "count": 1}`
	if got := Text(small); got != small {
		t.Fatalf("got %s", got)
	}
}

func TestKeysKeepTheirOrder(t *testing.T) {
	var b strings.Builder
	b.WriteString("{\n  \"summary\": \"all fine\",\n  \"zone\": \"fra1\",\n  \"numbers\": [")
	for i := range 900 {
		if i > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "%d", i)
	}
	b.WriteString("],\n  \"after\": true\n}")

	got := Text(b.String())
	if !strings.HasPrefix(got, `{"summary":"all fine","zone":"fra1","numbers":[0,1,2`) || !strings.HasSuffix(got, `899],"after":true}`) {
		t.Fatalf("got %s", got[:min(120, len(got))])
	}
}

func TestAListAtTheTopIsJustATable(t *testing.T) {
	var list []any
	for i := range 30 {
		list = append(list, map[string]any{"id": i, "name": fmt.Sprintf("project %d", i), "state": "READY"})
	}
	rows := asJSON(t, list)
	pretty, _ := json.MarshalIndent(rows, "", "  ")

	got := Text(string(pretty))
	if !strings.HasPrefix(got, "[table 1: 30 rows;") || !reflect.DeepEqual(parse(t, got), rows) {
		t.Fatalf("got %s", got)
	}
}

func TestTidyingIsFast(t *testing.T) {
	pretty, _ := json.MarshalIndent(asJSON(t, buildEvents(2000)), "", "  ")
	result := testing.Benchmark(func(b *testing.B) {
		for range b.N {
			Text(string(pretty))
		}
	})
	if per := result.NsPerOp(); per > 400_000_000 {
		t.Fatalf("tidying %d characters took %dms", len(pretty), per/1_000_000)
	}
}
