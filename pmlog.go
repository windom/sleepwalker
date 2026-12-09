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
)

func parseLog(r io.Reader) ([]event, error) {
	sc := bufio.NewScanner(r)
	// "Wake Requests" lines list every scheduled wake and run past the default 64 KB limit.
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	var evs []event
	for sc.Scan() {
		if ev, ok := parseLine(sc.Text()); ok {
			evs = append(evs, ev)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read power log: %w", err)
	}
	return evs, nil
}

func parseLine(line string) (event, bool) {
	if len(line) <= len(stampLayout) {
		return event{}, false
	}
	at, err := time.Parse(stampLayout, line[:len(stampLayout)])
	if err != nil {
		return event{}, false
	}
	cat, msg, ok := strings.Cut(line[len(stampLayout)+1:], "\t")
	if !ok {
		return event{}, false
	}

	ev := event{at: at, charge: -1}
	switch strings.TrimSpace(cat) {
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
			ev.causes = wakeCauses(m[1])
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
func wakeCauses(raw string) []string {
	var out []string
	for part := range strings.SplitSeq(raw, "/") {
		var words []string
		for _, w := range strings.Fields(part) {
			if !strings.Contains(w, ".") {
				words = append(words, w)
			}
		}
		if len(words) == 0 {
			continue
		}
		if l := causeLabel(strings.Join(words, " ")); l != "" && !slices.Contains(out, l) {
			out = append(out, l)
		}
	}
	return out
}

func causeLabel(s string) string {
	switch {
	case s == "rtc":
		// A timer fired; the part after the slash says which job asked for it.
		return ""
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
