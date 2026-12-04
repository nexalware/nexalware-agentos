package tools

import (
	"context"
	"fmt"
	"strings"
)

// Change is one change a built-in tool made, for the person to see as it happens.
//
// Fields:
//
//	Action: "created", "edited", "made", "copied", "moved", "deleted" or "ran".
//	Path: The file or folder, from the starting folder when inside it, else with the home folder as ~;
//	  for "ran", the command.
//	Diff: Lines removed ("- ") and added ("+ ") with a little context ("  "); empty when there is
//	  nothing to show.
type Change struct {
	Action  string
	Path    string
	Diff    string
	Added   int
	Removed int
}

// changesKey marks a context that carries a way to show the person each change.
type changesKey struct{}

// WithChanges returns a context whose calls show the person each change they make.
func WithChanges(ctx context.Context, show func(Change)) context.Context {
	return context.WithValue(ctx, changesKey{}, show)
}

// showChange passes a change to the person, when the call's context can.
func showChange(ctx context.Context, c Change) {
	if f, ok := ctx.Value(changesKey{}).(func(Change)); ok && f != nil {
		f(c)
	}
}

const (
	diffContext  = 2
	diffMaxLines = 40
	diffMaxBytes = 2 << 20
)

// textDiff shows how before became after: the changed lines with a little context, numbered from
// the new file, and how many lines were added and removed. Binary or very large files show nothing.
func textDiff(before, after string) (string, int, int) {
	if len(before)+len(after) > diffMaxBytes || strings.ContainsRune(before, 0) || strings.ContainsRune(after, 0) {
		return "", 0, 0
	}
	ops := lineOps(lines(before), lines(after))
	added, removed := 0, 0
	near := make([]bool, len(ops))
	for i, o := range ops {
		if o.kind == ' ' {
			continue
		}
		if o.kind == '+' {
			added++
		} else {
			removed++
		}
		for j := max(i-diffContext, 0); j <= min(i+diffContext, len(ops)-1); j++ {
			near[j] = true
		}
	}
	if added+removed == 0 {
		return "", 0, 0
	}
	var out []string
	for i, o := range ops {
		if !near[i] {
			if i > 0 && near[i-1] {
				out = append(out, "     …")
			}
			continue
		}
		switch o.kind {
		case '-':
			out = append(out, "     - "+o.text)
		default:
			out = append(out, fmt.Sprintf("%4d %c %s", o.line, o.kind, o.text))
		}
	}
	if len(out) > diffMaxLines {
		more := len(out) - diffMaxLines
		out = append(out[:diffMaxLines], fmt.Sprintf("     … %d more lines", more))
	}
	for i, l := range out {
		out[i] = clip(l, 200)
	}
	return strings.Join(out, "\n"), added, removed
}

// lineOp is one line of a diff: kept (' '), removed ('-') or added ('+'), with its number in the new file.
type lineOp struct {
	kind byte
	text string
	line int
}

// diffCells caps the comparison table; past it, the changed middle is shown as removed then added.
const diffCells = 4_000_000

// lineOps compares two lists of lines by their longest common part.
func lineOps(a, b []string) []lineOp {
	start := 0
	for start < len(a) && start < len(b) && a[start] == b[start] {
		start++
	}
	endA, endB := len(a), len(b)
	for endA > start && endB > start && a[endA-1] == b[endB-1] {
		endA--
		endB--
	}
	var ops []lineOp
	for i := range start {
		ops = append(ops, lineOp{' ', b[i], i + 1})
	}
	ma, mb := a[start:endA], b[start:endB]
	if len(ma)*len(mb) > diffCells {
		for _, l := range ma {
			ops = append(ops, lineOp{'-', l, 0})
		}
		for i, l := range mb {
			ops = append(ops, lineOp{'+', l, start + i + 1})
		}
	} else {
		n, m := len(ma), len(mb)
		common := make([][]int32, n+1)
		for i := range common {
			common[i] = make([]int32, m+1)
		}
		for i := n - 1; i >= 0; i-- {
			for j := m - 1; j >= 0; j-- {
				if ma[i] == mb[j] {
					common[i][j] = common[i+1][j+1] + 1
				} else {
					common[i][j] = max(common[i+1][j], common[i][j+1])
				}
			}
		}
		i, j := 0, 0
		for i < n || j < m {
			switch {
			case i < n && j < m && ma[i] == mb[j]:
				ops = append(ops, lineOp{' ', mb[j], start + j + 1})
				i++
				j++
			case i < n && (j == m || common[i+1][j] >= common[i][j+1]):
				ops = append(ops, lineOp{'-', ma[i], 0})
				i++
			default:
				ops = append(ops, lineOp{'+', mb[j], start + j + 1})
				j++
			}
		}
	}
	for i := endB; i < len(b); i++ {
		ops = append(ops, lineOp{' ', b[i], i + 1})
	}
	return ops
}

// lines splits text into lines without their line ends.
func lines(text string) []string {
	if text == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(strings.ReplaceAll(text, "\r\n", "\n"), "\n"), "\n")
}

// showEdit shows a file going from before to after; created when it did not exist.
func showEdit(ctx context.Context, path, before, after string, created bool) {
	diff, added, removed := textDiff(before, after)
	action := "edited"
	if created {
		action = "created"
	}
	showChange(ctx, Change{Action: action, Path: path, Diff: diff, Added: added, Removed: removed})
}
