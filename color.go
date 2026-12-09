package main

import (
	"os"
	"regexp"
)

// Color is kept to a few touches on a terminal: soft gray gridlines, and a
// color on the label of each kind of wake and of the note under it. The
// labels use the 256-color palette, which nearly every terminal has, for
// brighter hues than the basic eight: daylight for when someone used the
// Mac, moonlight for when it woke on its own, and a warm pink for who
// kept it up.
const (
	gray           = "38;5;244"   // mid gray
	fullWake       = "1;38;5;214" // bold amber
	backgroundWake = "38;5;141"   // lavender
	keptAwake      = "38;5;211"   // pink
	reset          = "\x1b[0m"
)

// paint wraps s in a color escape when on is set, and returns it bare otherwise.
func paint(on bool, code, s string) string {
	if !on || s == "" {
		return s
	}
	return "\x1b[" + code + "m" + s + reset
}

// useColor says whether stdout is a terminal that wants color: not when
// NO_COLOR (https://no-color.org) is set, or TERM is dumb.
func useColor() bool {
	if os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	fi, err := os.Stdout.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

var sgrRe = regexp.MustCompile("\x1b\\[[0-9;]*m")

// stripSGR removes color escapes, leaving the text a terminal would show.
func stripSGR(s string) string {
	return sgrRe.ReplaceAllString(s, "")
}

// carrySGR makes each of a paragraph's wrapped lines style itself: a style
// still open where one line ends is closed there and reopened on the next,
// so the padding and gridlines between them never pick up its color.
func carrySGR(lines []string) []string {
	var active string
	for i, l := range lines {
		out := active + l
		for _, m := range sgrRe.FindAllString(l, -1) {
			if m == reset {
				active = ""
			} else {
				active += m
			}
		}
		if active != "" {
			out += reset
		}
		lines[i] = out
	}
	return lines
}
