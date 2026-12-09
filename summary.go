package main

import (
	"slices"
	"time"
)

// cycle is one stretch awake: from a wake to the next sleep.
type cycle struct {
	start, end  time.Time
	full        bool
	causes      []string
	sleepReason string
	// before is the charge when the Mac last went to sleep, not when it woke,
	// so a drop that happened while asleep shows up on the wake after it.
	before, after int
	ac            bool
	open          bool                     // still awake when the log ends
	holders       map[string]time.Duration // who held a long background wake open, and for how long
}

func cycles(evs []event, now time.Time) []cycle {
	var out []cycle
	var cur *cycle
	last := -1
	for _, ev := range evs {
		switch ev.kind {
		case wake, darkWake:
			if cur != nil && ev.kind == wake && !cur.full {
				// A background wake that turned into a full one without sleeping in between.
				cur.full, cur.causes = true, ev.causes
				cur.ac = cur.ac || ev.ac
				break
			}
			if cur != nil {
				cur.end, cur.after = ev.at, last
				out = append(out, *cur)
			}
			before := last
			if before < 0 {
				before = ev.charge
			}
			cur = &cycle{start: ev.at, full: ev.kind == wake, causes: ev.causes, before: before, ac: ev.ac}
		case sleep:
			// A sleep with no wake before it means the log starts mid-cycle.
			if cur == nil {
				break
			}
			cur.end, cur.sleepReason, cur.after = ev.at, ev.reason, ev.charge
			if cur.after < 0 {
				cur.after = last
			}
			cur.ac = cur.ac || ev.ac
			out = append(out, *cur)
			cur = nil
		}
		if ev.charge >= 0 {
			last = ev.charge
		}
	}
	if cur != nil {
		cur.end, cur.after, cur.open = now, last, true
		out = append(out, *cur)
	}
	return out
}

// row is one line of the table: a single wake, or a run of background wakes.
type row struct {
	start, end      time.Time
	full, open      bool
	wakes           int
	causes          []string
	sleepReason     string
	from, to        int
	ac              bool
	awake, minAwake time.Duration
	maxAwake        time.Duration
	holders         map[string]time.Duration
}

func rows(cs []cycle) []row {
	var out []row
	for _, c := range cs {
		d := c.end.Sub(c.start)
		if n := len(out); n > 0 && joins(out[n-1], c) {
			r := &out[n-1]
			r.end = c.end
			r.wakes++
			r.awake += d
			r.minAwake = min(r.minAwake, d)
			r.maxAwake = max(r.maxAwake, d)
			for _, x := range c.causes {
				if !slices.Contains(r.causes, x) {
					r.causes = append(r.causes, x)
				}
			}
			r.addHolders(c.holders)
			continue
		}
		r := row{
			start: c.start, end: c.end,
			full: c.full, open: c.open,
			wakes:       1,
			causes:      slices.Clone(c.causes),
			sleepReason: c.sleepReason,
			from:        c.before, to: c.after,
			ac:    c.ac,
			awake: d, minAwake: d, maxAwake: d,
		}
		r.addHolders(c.holders)
		out = append(out, r)
	}
	return out
}

func (r *row) addHolders(hs map[string]time.Duration) {
	for p, d := range hs {
		if r.holders == nil {
			r.holders = map[string]time.Duration{}
		}
		r.holders[p] += d
	}
}

// joins folds runs of background wakes in which the charge held steady,
// so a quiet night is one row and every change in charge gets a row of its own.
func joins(r row, c cycle) bool {
	return !r.full && !c.full && !c.open && r.ac == c.ac &&
		r.from == r.to && c.before == r.to && c.after == r.to
}
