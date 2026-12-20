// Package tidy writes tool results compactly without losing anything, so they cost fewer tokens.
package tidy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

const (
	minRows  = 3
	minChars = 2000
)

// object is a JSON object that keeps its keys in order.
type object struct {
	keys   []string
	values map[string]any
}

// table is a list of similar records written once as rows.
type table struct {
	rows    []object
	columns []string
	same    object
}

// Text returns s written compactly: JSON without spaces, with lists of records as tables; small or other text unchanged.
func Text(s string) string {
	trimmed := strings.TrimSpace(s)
	if len(s) < minChars || trimmed == "" || (trimmed[0] != '{' && trimmed[0] != '[') {
		return s
	}
	dec := json.NewDecoder(strings.NewReader(trimmed))
	dec.UseNumber()
	v, err := read(dec)
	if err != nil {
		return s
	}
	if _, err := dec.Token(); err != io.EOF {
		return s
	}
	best := encode(v)
	var tables []table
	replaced := tabulate(v, &tables)
	if len(tables) > 0 {
		var b strings.Builder
		if head := encode(replaced); head != encode(marker(1)) {
			b.WriteString(head + "\n")
		}
		for i, t := range tables {
			t.write(&b, i+1)
		}
		if out := strings.TrimRight(b.String(), "\n"); len(out) < len(best) {
			best = out
		}
	}
	if len(best) >= len(s) {
		return s
	}
	return best
}

// read reads one JSON value, keeping the order of object keys.
func read(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch d := tok.(type) {
	case json.Delim:
		switch d {
		case '{':
			o := object{values: map[string]any{}}
			for dec.More() {
				k, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, _ := k.(string)
				v, err := read(dec)
				if err != nil {
					return nil, err
				}
				if _, dup := o.values[key]; !dup {
					o.keys = append(o.keys, key)
				}
				o.values[key] = v
			}
			_, err := dec.Token()
			return o, err
		case '[':
			list := []any{}
			for dec.More() {
				v, err := read(dec)
				if err != nil {
					return nil, err
				}
				list = append(list, v)
			}
			_, err := dec.Token()
			return list, err
		}
		return nil, fmt.Errorf("unexpected %v", d)
	}
	return tok, nil
}

// marker stands where a table was taken out of the JSON.
func marker(n int) string {
	return fmt.Sprintf("[table %d below]", n)
}

// tabulate replaces lists of records with markers and collects them as tables.
func tabulate(v any, tables *[]table) any {
	switch x := v.(type) {
	case object:
		out := object{keys: x.keys, values: make(map[string]any, len(x.values))}
		for _, k := range x.keys {
			out.values[k] = tabulate(x.values[k], tables)
		}
		return out
	case []any:
		if rows, ok := records(x); ok {
			*tables = append(*tables, newTable(rows))
			return marker(len(*tables))
		}
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = tabulate(val, tables)
		}
		return out
	}
	return v
}

// records returns a list as records when it has enough of them and nothing else.
func records(list []any) ([]object, bool) {
	if len(list) < minRows {
		return nil, false
	}
	rows := make([]object, 0, len(list))
	for _, item := range list {
		o, ok := item.(object)
		if !ok || len(o.keys) == 0 {
			return nil, false
		}
		rows = append(rows, o)
	}
	return rows, true
}

// newTable finds the columns in the order they first appear, and the fields that are the same in every row.
func newTable(rows []object) table {
	t := table{rows: rows, same: object{values: map[string]any{}}}
	var keys []string
	present := map[string]int{}
	for _, r := range rows {
		for _, k := range r.keys {
			if present[k] == 0 {
				keys = append(keys, k)
			}
			present[k]++
		}
	}
	for _, k := range keys {
		if present[k] == len(rows) && sameInAll(rows, k) {
			t.same.keys = append(t.same.keys, k)
			t.same.values[k] = rows[0].values[k]
			continue
		}
		t.columns = append(t.columns, k)
	}
	return t
}

// sameInAll reports whether a field has the same value in every row.
func sameInAll(rows []object, k string) bool {
	first := encode(rows[0].values[k])
	for _, r := range rows[1:] {
		if encode(r.values[k]) != first {
			return false
		}
	}
	return true
}

// write writes the table: what it is, the shared fields, the column names, then one row per record.
func (t table) write(b *strings.Builder, n int) {
	fmt.Fprintf(b, "[table %d: %d rows; columns split by |; in text, \\n is a new line, \\| is a | and \\\\ is a \\; "+
		"quoted cells are JSON; an empty cell means the field is missing]\n", n, len(t.rows))
	if len(t.same.keys) > 0 {
		b.WriteString("same in every row: " + encode(t.same) + "\n")
	}
	names := make([]string, len(t.columns))
	for i, c := range t.columns {
		names[i] = cell(c)
	}
	b.WriteString(strings.Join(names, "|") + "\n")
	for _, r := range t.rows {
		cells := make([]string, len(t.columns))
		for i, c := range t.columns {
			if v, ok := r.values[c]; ok {
				cells[i] = cell(v)
			}
		}
		b.WriteString(strings.Join(cells, "|") + "\n")
	}
}

// cell writes one value: text as it is with line breaks and bars marked, unless it could be read as JSON; else compact JSON.
func cell(v any) string {
	if s, ok := v.(string); ok {
		raw := strings.NewReplacer(`\`, `\\`, "|", `\|`, "\n", `\n`, "\r", `\r`).Replace(s)
		if raw != "" && !json.Valid([]byte(raw)) {
			return raw
		}
	}
	return strings.ReplaceAll(encode(v), "|", `|`)
}

// encode writes v as compact JSON in its own key order, without escaping <, > and &.
func encode(v any) string {
	var b strings.Builder
	write(&b, v)
	return b.String()
}

// write writes one value as compact JSON.
func write(b *strings.Builder, v any) {
	switch x := v.(type) {
	case object:
		b.WriteByte('{')
		for i, k := range x.keys {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(quote(k))
			b.WriteByte(':')
			write(b, x.values[k])
		}
		b.WriteByte('}')
	case []any:
		b.WriteByte('[')
		for i, item := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			write(b, item)
		}
		b.WriteByte(']')
	case string:
		b.WriteString(quote(x))
	case json.Number:
		b.WriteString(x.String())
	case bool:
		b.WriteString(fmt.Sprint(x))
	case nil:
		b.WriteString("null")
	}
}

// quote writes a JSON string without escaping <, > and &.
func quote(s string) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimSuffix(buf.String(), "\n")
}
