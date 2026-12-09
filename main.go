// Command sleepwalker summarizes when a Mac slept, woke and lost charge,
// from the power management log that `pmset -g log` prints.
package main

import (
	"bytes"
	"cmp"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

func main() {
	window := flag.Duration("since", 24*time.Hour, "how far back to look")
	file := flag.String("file", "", "read saved `pmset -g log` output instead of running pmset")
	flag.Parse()
	if err := run(os.Stdout, *window, *file, useColor()); err != nil {
		fmt.Fprintln(os.Stderr, "sleepwalker:", err)
		os.Exit(1)
	}
}

func run(w io.Writer, window time.Duration, file string, color bool) error {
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
	evs, holds, err := parseLog(src)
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
	attachHolders(cs, holds)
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
	render(w, rows(cs[first:]), since, color)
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

func render(w io.Writer, rs []row, since time.Time, color bool) {
	fmt.Fprintf(w, "Since %s\n\n", since.Format("Mon Jan 2 15:04"))
	defer fmt.Fprintln(w)
	if len(rs) == 0 {
		fmt.Fprintln(w, "No wakes in this window.")
		return
	}

	t := table{
		header: []string{"Time", "Battery", "Event", "Awake"},
		caps:   []int{0, 0, eventWidth},
		color:  color,
	}
	chargeWidth := 0
	for _, r := range rs {
		chargeWidth = max(chargeWidth, textWidth(charge(r)))
	}
	var day string
	for _, r := range rs {
		d := r.start.Format("2006-01-02")
		event := eventCell(r, color)
		if n := holdersNote(r, color); n != "" {
			event += "\n" + n
		}
		if d != day {
			t.divide()
		}
		t.add(timeCell(r, d != day), batteryCell(r, chargeWidth), event, awakeCell(r))
		day = d
	}
	t.write(w)
}

// eventWidth fits the longest one-line events, like a full wake opened by
// the lid and closed by it, and wraps the lists of causes and holders.
const eventWidth = 60

// holdersNote lists who held long background wakes open, longest first.
// The top three tell the story; past that it's a list of names. Like the
// event above it, only its label is colored.
func holdersNote(r row, color bool) string {
	const shown = 3
	if len(r.holders) == 0 {
		return ""
	}
	ps := slices.Collect(maps.Keys(r.holders))
	slices.SortFunc(ps, func(a, b string) int {
		if c := cmp.Compare(r.holders[b], r.holders[a]); c != 0 {
			return c
		}
		return strings.Compare(a, b)
	})
	var parts []string
	for _, p := range ps[:min(len(ps), shown)] {
		parts = append(parts, p+" "+fmtDur(r.holders[p]))
	}
	if n := len(ps) - shown; n > 0 {
		parts = append(parts, fmt.Sprintf("+%d more", n))
	}
	return paint(color, keptAwake, "Kept awake by") + " " + strings.Join(parts, ", ")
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

func charge(r row) string {
	s := pct(r.from)
	switch {
	case r.to > r.from:
		s += " ↗ " + pct(r.to)
	case r.to < r.from:
		s += " ↘ " + pct(r.to)
	}
	return s
}

// batteryCell pads the charge to width before the AC mark, so the mark
// sits flush right in the column whatever the charge reads.
func batteryCell(r row, width int) string {
	s := charge(r)
	if r.ac {
		s += strings.Repeat(" ", width-textWidth(s)) + " AC"
	}
	return s
}

// eventCell colors the kind of wake, so the times someone used the Mac
// stand apart from the times it woke on its own.
func eventCell(r row, color bool) string {
	var b strings.Builder
	switch {
	case r.full:
		b.WriteString(paint(color, fullWake, "Full wake"))
	case r.wakes == 1:
		b.WriteString(paint(color, backgroundWake, "Background wake"))
	default:
		b.WriteString(paint(color, backgroundWake, fmt.Sprintf("Background wakes %d", r.wakes)))
	}
	if len(r.causes) > 0 {
		fmt.Fprintf(&b, " (%s)", strings.Join(r.causes, ", "))
	}
	switch {
	case r.full && r.open:
		b.WriteString(" → still awake")
	case r.full && r.sleepReason != "":
		b.WriteString(" → ")
		b.WriteString(r.sleepReason)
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
	return lo + "–" + hi + " each"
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
