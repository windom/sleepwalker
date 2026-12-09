package main

import (
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// table lays out rows in aligned columns. A cell may hold several
// lines, separated by "\n", and a column with a cap wraps its lines at word
// boundaries to fit, so one long cell can't push every later column right.
// Cells may carry color escapes; they take no room. A tab splits a line:
// what follows it sits flush right in the column, and only what precedes
// it wraps.
type table struct {
	header []string
	caps   []int // per column; 0 means no cap
	rows   [][]string
	breaks map[int]bool // rows that start a new group, under a rule of their own
	color  bool         // draw the gridlines in a soft gray, for a terminal
}

func (t *table) add(cells ...string) {
	t.rows = append(t.rows, cells)
}

// divide draws a rule above the next row added.
func (t *table) divide() {
	if len(t.rows) == 0 {
		return
	}
	if t.breaks == nil {
		t.breaks = map[int]bool{}
	}
	t.breaks[len(t.rows)] = true
}

func (t *table) write(w io.Writer) {
	// Split and wrap every cell first: the widths come from what gets printed.
	// A row may have more cells than the header; those columns go unnamed.
	cols := len(t.header)
	for _, cells := range t.rows {
		cols = max(cols, len(cells))
	}
	widths := make([]int, cols)
	for i, h := range t.header {
		widths[i] = lineWidth(h)
	}
	lines := make([][][]string, len(t.rows))
	for r, cells := range t.rows {
		lines[r] = make([][]string, cols)
		for c, cell := range cells {
			for para := range strings.SplitSeq(cell, "\n") {
				left, right, split := strings.Cut(para, "\t")
				ls := carrySGR(wrap(left, t.cap(c)))
				if split {
					ls[len(ls)-1] += "\t" + right
				}
				lines[r][c] = append(lines[r][c], ls...)
			}
			for _, l := range lines[r][c] {
				widths[c] = max(widths[c], lineWidth(l))
			}
		}
	}

	// Dotted lines between the columns and under the header, with no
	// border around the outside: they guide the eye without boxing it in.
	const (
		dash = "┈"
		bar  = "┊"
	)
	grid := func(s string) string { return paint(t.color, gray, s) }
	rule := func() {
		var b strings.Builder
		for i, n := range widths {
			pad := 2 // the spaces either side of a bar
			if i > 0 {
				b.WriteString(bar)
			}
			if i == 0 || i == len(widths)-1 {
				pad = 1
			}
			if len(widths) == 1 {
				pad = 0
			}
			b.WriteString(strings.Repeat(dash, n+pad))
		}
		fmt.Fprintln(w, grid(b.String()))
	}
	sep := " " + grid(bar) + " "
	line := func(cells []string) {
		var b strings.Builder
		for i, n := range widths {
			var c string
			if i < len(cells) {
				c = fill(cells[i], n)
			}
			if i > 0 {
				b.WriteString(sep)
			}
			b.WriteString(c)
			if i < len(widths)-1 {
				b.WriteString(strings.Repeat(" ", n-textWidth(c)))
			}
		}
		fmt.Fprintln(w, strings.TrimRight(b.String(), " "))
	}

	line(t.header)
	rule()
	for r, cells := range lines {
		if t.breaks[r] {
			rule()
		}
		height := 0
		for _, ls := range cells {
			height = max(height, len(ls))
		}
		for n := range height {
			out := make([]string, len(cells))
			for c, ls := range cells {
				if n < len(ls) {
					out[c] = ls[n]
				}
			}
			line(out)
		}
	}
}

func (t *table) cap(col int) int {
	if col < len(t.caps) {
		return t.caps[col]
	}
	return 0
}

// wrap breaks s into lines of at most width characters. It breaks between
// the items of a comma-separated list where it can, so "powerd check" or
// "media analysis 1h00m" stay whole, and between words only within an item
// too long for a line. A single word longer than width gets a line of its
// own rather than being cut.
func wrap(s string, width int) []string {
	if width <= 0 || textWidth(s) <= width {
		return []string{s}
	}
	var units []string
	for item := range strings.SplitAfterSeq(s, ", ") {
		item = strings.TrimSpace(item)
		if textWidth(item) > width {
			units = append(units, strings.Fields(item)...)
		} else {
			units = append(units, item)
		}
	}
	var out []string
	var cur string
	for _, u := range units {
		switch {
		case cur == "":
			cur = u
		case textWidth(cur)+1+textWidth(u) <= width:
			cur += " " + u
		default:
			out = append(out, cur)
			cur = u
		}
	}
	return append(out, cur)
}

// lineWidth is the room a line needs: a split line keeps at least one space
// between its two sides.
func lineWidth(l string) int {
	left, right, split := strings.Cut(l, "\t")
	if !split {
		return textWidth(l)
	}
	return textWidth(left) + 1 + textWidth(right)
}

// fill widens a split line to width, pushing its right side to the edge.
func fill(l string, width int) string {
	left, right, split := strings.Cut(l, "\t")
	if !split {
		return l
	}
	gap := width - textWidth(left) - textWidth(right)
	return left + strings.Repeat(" ", gap) + right
}

// textWidth counts the characters a terminal shows: not bytes, and not
// the color escapes around them.
func textWidth(s string) int {
	return utf8.RuneCountInString(stripSGR(s))
}
