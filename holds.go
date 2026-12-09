package main

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// hold is a stretch during which a process held the Mac awake.
type hold struct {
	holder     string
	start, end time.Time
}

// assertionRe matches lines like
//
//	PID 56739(findmydeviced) Released InteractivePushServiceTask "com.apple.icloud.findmydeviced-Locating-60216C140" 00:02:00  id:0x0x120000955f [System: No Assertions]
//
// where the time is how long the assertion had been held. The name runs to
// the last quote before the time, so a quote inside it doesn't break the match.
var assertionRe = regexp.MustCompile(`^PID \d+\(([^)]*)\) (\w+) (\w+) "(.*)" (\d+):(\d\d):(\d\d)\s+id:(\S+)`)

// actionIDRe finds just the action and id, for lines too odd for assertionRe.
var actionIDRe = regexp.MustCompile(`^PID \d+\([^)]*\) (\w+) .*\bid:(\S+)`)

var releases = map[string]bool{"Released": true, "TimedOut": true, "ClientDied": true, "TurnedOff": true}

// keepsAwake lists the assertion types that hold a background wake open.
// The user-idle and display ones only count with the display on: an app can
// hold PreventUserIdleSystemSleep for half an hour while the Mac sleeps and
// wakes underneath it.
var keepsAwake = map[string]bool{
	"PreventSystemSleep":         true,
	"BackgroundTask":             true,
	"ApplePushServiceTask":       true,
	"InteractivePushServiceTask": true,
	"InternalPreventSleep":       true,
	"MaintenanceWake":            true,
	"NetworkClientActive":        true,
}

// holdTracker turns assertion lines into holds. A release line carries how
// long the assertion was held, so its start is known even when the line that
// created it came before the log does.
type holdTracker struct {
	open map[string]hold // by assertion id
	done []hold
}

func (t *holdTracker) see(at time.Time, msg string) {
	m := assertionRe.FindStringSubmatch(msg)
	if m == nil {
		// Without a name and duration there's no hold to record, but a release
		// must still end the hold it belongs to; otherwise finish would stretch
		// it to the end of the log and blame it for every later wake.
		if a := actionIDRe.FindStringSubmatch(msg); a != nil && releases[a[1]] {
			if h, ok := t.open[a[2]]; ok {
				h.end = at
				t.done = append(t.done, h)
				delete(t.open, a[2])
			}
		}
		return
	}
	if !keepsAwake[m[3]] {
		return
	}
	holder, action, id := holderName(m[1], m[4]), m[2], m[8]
	switch {
	case action == "Created", action == "TurnedOn":
		t.open[id] = hold{holder: holder, start: at}
	case releases[action]:
		hh, _ := strconv.Atoi(m[5])
		mm, _ := strconv.Atoi(m[6])
		ss, _ := strconv.Atoi(m[7])
		held := time.Duration(hh)*time.Hour + time.Duration(mm)*time.Minute + time.Duration(ss)*time.Second
		t.done = append(t.done, hold{holder: holder, start: at.Add(-held), end: at})
		delete(t.open, id)
	}
}

// holderName names who held an assertion. dasd holds them for the jobs it
// runs and powerd lingers awake by policy, so for those two the assertion's
// own name says more than the process does.
func holderName(process, name string) string {
	switch process {
	case "dasd":
		// Names look like "DASActivity:501:com.apple.knowledgestore.sync".
		return jobLabel(process, "", name)
	case "powerd":
		switch {
		case strings.Contains(name, "acwakelinger"):
			return "powerd AC linger"
		case strings.Contains(name, "darkwakelinger"):
			return "powerd linger"
		case strings.Contains(name, "wakeschedule"):
			return "powerd wake schedule"
		}
	}
	return process
}

// finish closes the holds still open at the end of the log.
func (t *holdTracker) finish(last time.Time) []hold {
	for _, h := range t.open {
		h.end = last
		t.done = append(t.done, h)
	}
	return t.done
}

const (
	// A background wake usually lasts seconds; past this it's worth saying who held it.
	longWake = 30 * time.Second
	// Shorter holds are powerd's own housekeeping, which happens in every wake.
	minHold = 10 * time.Second
)

// attachHolders records, for each long background wake, how long each
// holder kept it awake.
func attachHolders(cs []cycle, hs []hold) {
	for i := range cs {
		c := &cs[i]
		if c.full || c.end.Sub(c.start) < longWake {
			continue
		}
		byHolder := map[string][]hold{}
		for _, h := range hs {
			if h.start.Before(c.end) && h.end.After(c.start) {
				h.start, h.end = later(h.start, c.start), earlier(h.end, c.end)
				byHolder[h.holder] = append(byHolder[h.holder], h)
			}
		}
		for holder, spans := range byHolder {
			if d := covered(spans); d >= minHold {
				if c.holders == nil {
					c.holders = map[string]time.Duration{}
				}
				c.holders[holder] = d
			}
		}
	}
}

// covered is the time during which at least one of the spans was held. A
// process often holds several assertions at once, which must count once.
func covered(spans []hold) time.Duration {
	slices.SortFunc(spans, func(a, b hold) int { return a.start.Compare(b.start) })
	var total time.Duration
	var end time.Time
	for _, s := range spans {
		start := later(s.start, end)
		if s.end.After(start) {
			total += s.end.Sub(start)
			end = s.end
		}
	}
	return total
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
