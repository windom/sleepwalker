// Command sleepwalker summarizes when a Mac slept, woke and lost charge,
// from the power management log that `pmset -g log` prints.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

func main() {
	window := flag.Duration("since", 24*time.Hour, "how far back to look")
	file := flag.String("file", "", "read saved `pmset -g log` output instead of running pmset")
	flag.Parse()
	if err := run(os.Stdout, *window, *file); err != nil {
		fmt.Fprintln(os.Stderr, "sleepwalker:", err)
		os.Exit(1)
	}
}

func run(w io.Writer, window time.Duration, file string) error {
	var src io.Reader
	if file == "" {
		out, err := exec.Command("pmset", "-g", "log").Output()
		if err != nil {
			return fmt.Errorf("pmset -g log: %w", err)
		}
		src = bytes.NewReader(out)
	} else {
		f, err := os.Open(file)
		if err != nil {
			return err
		}
		defer f.Close()
		src = f
	}
	evs, err := parseLog(src)
	if err != nil {
		return err
	}
	if len(evs) == 0 {
		return fmt.Errorf("no sleep or wake events in the power log")
	}

	// A saved log is summarized as of its last line, not as of today.
	now := time.Now()
	if file != "" {
		now = evs[len(evs)-1].at
	}
	cs := cycles(evs, now)
	if n := len(cs); file == "" && n > 0 && cs[n-1].open {
		// The log only records charge at wakes and sleeps; ask for the reading now.
		if pct, ac, ok := currentCharge(); ok {
			cs[n-1].after, cs[n-1].ac = pct, cs[n-1].ac || ac
		}
	}

	since := now.Add(-window)
	first := len(cs)
	for i, c := range cs {
		if !c.end.Before(since) {
			first = i
			break
		}
	}
	render(w, rows(cs[first:]), since)
	return nil
}

var battRe = regexp.MustCompile(`(\d+)%;`)

func currentCharge() (pct int, ac, ok bool) {
	out, err := exec.Command("pmset", "-g", "batt").Output()
	if err != nil {
		return 0, false, false
	}
	m := battRe.FindSubmatch(out)
	if m == nil {
		return 0, false, false
	}
	pct, _ = strconv.Atoi(string(m[1]))
	return pct, bytes.Contains(out, []byte("'AC Power'")), true
}

func render(w io.Writer, rs []row, since time.Time) {
	fmt.Fprintf(w, "Since %s\n\n", since.Format("Mon Jan 2 15:04"))
	if len(rs) == 0 {
		fmt.Fprintln(w, "No wakes in this window.")
		return
	}

	table := [][]string{{"Time", "Battery", "Event", "Awake"}}
	var day string
	for _, r := range rs {
		d := r.start.Format("2006-01-02")
		table = append(table, []string{timeCell(r, d != day), batteryCell(r), eventCell(r), awakeCell(r)})
		day = d
	}
	writeTable(w, table)
}

func writeTable(w io.Writer, table [][]string) {
	widths := make([]int, len(table[0]))
	for _, cells := range table {
		for i, c := range cells {
			widths[i] = max(widths[i], len(c))
		}
	}
	line := func(cells []string) {
		var b strings.Builder
		for i, c := range cells {
			if i == len(cells)-1 {
				b.WriteString(c)
				break
			}
			fmt.Fprintf(&b, "%-*s  ", widths[i], c)
		}
		fmt.Fprintln(w, strings.TrimRight(b.String(), " "))
	}
	line(table[0])
	rule := make([]string, len(widths))
	for i, n := range widths {
		rule[i] = strings.Repeat("-", n)
	}
	line(rule)
	for _, cells := range table[1:] {
		line(cells)
	}
}

// timeCell names the date only on a day's first row, and pads the others
// to the same width so the clock times line up.
func timeCell(r row, withDate bool) string {
	const clock = "15:04"
	prefix := "       "
	if withDate {
		prefix = r.start.Format("Jan 02 ")
	}
	s := r.start.Format(clock)
	switch e := r.end.Format(clock); {
	case r.open:
		s += " - now"
	case e != s:
		s += " - " + e
	}
	return prefix + s
}

func batteryCell(r row) string {
	s := pct(r.from)
	if r.to != r.from {
		s += " -> " + pct(r.to)
	}
	if r.ac {
		s += " AC"
	}
	return s
}

func eventCell(r row) string {
	var b strings.Builder
	switch {
	case r.full:
		b.WriteString("Full wake")
	case r.wakes == 1:
		b.WriteString("Background wake")
	default:
		fmt.Fprintf(&b, "Background wakes x%d", r.wakes)
	}
	if len(r.causes) > 0 {
		fmt.Fprintf(&b, " (%s)", strings.Join(r.causes, ", "))
	}
	switch {
	case r.full && r.open:
		b.WriteString(" -> still awake")
	case r.full && r.sleepReason != "":
		b.WriteString(" -> " + r.sleepReason)
	}
	return b.String()
}

func awakeCell(r row) string {
	switch {
	case r.open:
		return fmtDur(r.awake) + " so far"
	case r.wakes == 1:
		return fmtDur(r.awake)
	}
	lo, hi := fmtDur(r.minAwake), fmtDur(r.maxAwake)
	if lo == hi {
		return lo + " each"
	}
	return lo + "-" + hi + " each"
}

func pct(p int) string {
	if p < 0 {
		return "?"
	}
	return strconv.Itoa(p) + "%"
}

func fmtDur(d time.Duration) string {
	d = d.Round(time.Second)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
}
