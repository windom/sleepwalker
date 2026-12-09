package main

import (
	"bufio"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type kind int

const (
	sleep    kind = iota
	wake          // full wake: display on, someone is usually at the Mac
	darkWake      // background wake with the display off
)

// event is one Sleep, Wake or DarkWake line of `pmset -g log`.
type event struct {
	at     time.Time
	kind   kind
	causes []string // why it woke, in words a person can read
	reason string   // why it went to sleep, likewise
	charge int      // percent; -1 when the line has none
	ac     bool
}

// Every line starts with a stamp in the offset the Mac was in at the time,
// followed by a space-padded category and a tab.
const stampLayout = "2006-01-02 15:04:05 -0700"

var (
	chargeRe      = regexp.MustCompile(`(?i)using (ac|batt)\s*\(charge:\s*(\d+)`)
	wakeCauseRe   = regexp.MustCompile(`due to (.*?) Using `)
	sleepReasonRe = regexp.MustCompile(`due to '([^']*)'`)

	// The request the timer was set for is the one marked with a star.
	starredRe = regexp.MustCompile(`\[\*([^\]]*)\]`)
	processRe = regexp.MustCompile(`process=(\S+)`)
	requestRe = regexp.MustCompile(`request=(\S+)`)
	infoRe    = regexp.MustCompile(`info="([^"]*)"`)
)

func parseLog(r io.Reader) ([]event, []hold, error) {
	sc := bufio.NewScanner(r)
	// "Wake Requests" lines list every scheduled wake and run past the default 64 KB limit.
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	var evs []event
	holds := holdTracker{open: map[string]hold{}}
	var last time.Time
	// Going to sleep logs the pending wake requests, so the latest list names
	// the job behind the next timer wake.
	var job string
	for sc.Scan() {
		at, cat, msg, ok := splitLine(sc.Text())
		if !ok {
			continue
		}
		last = at
		switch cat {
		case "Wake Requests":
			job = nextJob(msg)
			continue
		case "Assertions":
			holds.see(at, msg)
			continue
		}
		ev, ok := parseEvent(at, cat, msg, job)
		if !ok {
			continue
		}
		if ev.kind != sleep {
			job = ""
		}
		evs = append(evs, ev)
	}
	if err := sc.Err(); err != nil {
		return nil, nil, fmt.Errorf("read power log: %w", err)
	}
	return evs, holds.finish(last), nil
}

func splitLine(line string) (at time.Time, cat, msg string, ok bool) {
	if len(line) <= len(stampLayout) {
		return at, "", "", false
	}
	at, err := time.Parse(stampLayout, line[:len(stampLayout)])
	if err != nil {
		return at, "", "", false
	}
	cat, msg, ok = strings.Cut(line[len(stampLayout)+1:], "\t")
	return at, strings.TrimSpace(cat), msg, ok
}

func parseEvent(at time.Time, cat, msg, job string) (event, bool) {
	ev := event{at: at, charge: -1}
	switch cat {
	case "Sleep":
		ev.kind = sleep
		if m := sleepReasonRe.FindStringSubmatch(msg); m != nil {
			ev.reason = sleepLabel(m[1])
		}
	case "Wake":
		ev.kind = wake
	case "DarkWake":
		ev.kind = darkWake
	default:
		return event{}, false
	}
	if ev.kind != sleep {
		if m := wakeCauseRe.FindStringSubmatch(msg); m != nil {
			ev.causes = wakeCauses(m[1], job)
		}
	}
	if m := chargeRe.FindStringSubmatch(msg); m != nil {
		ev.charge, _ = strconv.Atoi(m[2])
		ev.ac = strings.EqualFold(m[1], "ac")
	}
	return ev, true
}

// wakeCauses turns "smc.70070000 lid SMC.OutboxNotEmpty/HID Activity" into
// [lid opened, keyboard/trackpad]. Words with a dot in them are hardware
// addresses and register names, which mean nothing to a person.
//
// "rtc" means a timer fired, and the part after its slash says only what kind
// of timer (SleepService, Maintenance). When the job that set it is known,
// it takes that part's place.
func wakeCauses(raw, job string) []string {
	var out []string
	add := func(l string) {
		if l != "" && !slices.Contains(out, l) {
			out = append(out, l)
		}
	}
	afterRTC := false
	for part := range strings.SplitSeq(raw, "/") {
		var words []string
		hasRTC := false
		for w := range strings.FieldsSeq(part) {
			switch {
			case w == "rtc":
				hasRTC = true
			case !strings.Contains(w, "."):
				words = append(words, w)
			}
		}
		if len(words) > 0 {
			l := causeLabel(strings.Join(words, " "))
			if afterRTC && job != "" {
				l = job
			}
			add(l)
		}
		afterRTC = hasRTC
	}
	if afterRTC {
		add(job)
	}
	return out
}

func causeLabel(s string) string {
	switch {
	case strings.Contains(s, "wifibt"), strings.Contains(s, "bluetooth"):
		return "Wi-Fi/BT"
	case s == "lid":
		return "lid opened"
	case s == "HID Activity":
		return "keyboard/trackpad"
	case s == "UserActivity Assertion":
		return "user activity"
	case s == "Maintenance":
		return "maintenance"
	}
	return s
}

// nextJob names the starred request in a "Wake Requests" line, or returns ""
// when none is starred.
func nextJob(msg string) string {
	m := starredRe.FindStringSubmatch(msg)
	if m == nil {
		return ""
	}
	field := func(re *regexp.Regexp) string {
		if f := re.FindStringSubmatch(m[1]); f != nil {
			return f[1]
		}
		return ""
	}
	return jobLabel(field(processRe), field(requestRe), field(infoRe))
}

func jobLabel(process, request, info string) string {
	switch {
	case strings.Contains(info, "intelligenceplatform"):
		return "Apple Intelligence"
	case strings.Contains(info, "travelEngine"):
		return "calendar travel time"
	case info == "com.apple.obc":
		return "optimized charging"
	case strings.Contains(info, "Weekly Usage Report"):
		return "Screen Time report"
	case strings.Contains(info, "osanalytics"):
		return "analytics"
	case strings.Contains(info, "mediaanalysisd"), strings.Contains(info, "photoanalysisd"):
		return "media analysis"
	case info == "DHCP lease renewal":
		return "DHCP renewal"
	case request == "CSPNEvaluation":
		return "powerd check"
	case info == "":
		// Assertion holders come through here with no request.
		return strings.TrimSpace(process + " " + request)
	}
	// Scheduler jobs look like "com.apple.dasd:501:com.apple.bluetooth.CBMetrics"
	// and alarms like "com.apple.alarm.user-invisible-<name>,938": keep the name.
	name := info[strings.LastIndex(info, ":")+1:]
	name, _, _ = strings.Cut(name, ",")
	name = strings.TrimPrefix(name, "com.apple.alarm.user-invisible-")
	if name = strings.TrimPrefix(name, "com.apple."); name == "" {
		return process
	}
	return name
}

func sleepLabel(r string) string {
	switch r {
	case "Clamshell Sleep":
		return "lid closed"
	case "Idle Sleep":
		return "idle"
	case "Software Sleep":
		return "put to sleep"
	case "Maintenance Sleep", "Sleep Service Back to Sleep":
		return "back to sleep"
	}
	return r
}
