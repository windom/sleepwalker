package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// logLine builds a line the way pmset prints it: stamp, padded category, tab, message.
func logLine(clock, cat, msg string) string {
	return fmt.Sprintf("2026-12-09 %s +0200 %-20s\t%s", clock, cat, msg)
}

func darkWakeLine(clock, cause string, charge int) string {
	return logLine(clock, "DarkWake", fmt.Sprintf(
		"DarkWake from Deep Idle [CDNP] : due to %s Using BATT (Charge:%d%%) 2 secs", cause, charge))
}

func sleepLine(clock, reason string, charge int) string {
	return logLine(clock, "Sleep", fmt.Sprintf(
		"Entering Sleep state due to '%s':TCPKeepAlive=active Using Batt (Charge:%d%%) 900 secs", reason, charge))
}

const (
	timer  = "NUB.SPMI0.SW3 nub-spmi0.0x02 rtc/SleepService"
	maint  = "NUB.SPMI0.SW3 nub-spmi0.0x02 rtc/Maintenance"
	wifi   = "smc.70070000 wifibt SMC.OutboxNotEmpty/"
	lidHID = "smc.70070000 lid SMC.OutboxNotEmpty/HID Activity"
)

// The afternoon the battery fell from 28% to 19% with the lid closed.
var afternoon = []string{
	"PM ASL data store: /var/log/powermanagement",
	darkWakeLine("12:55:48", wifi, 28),
	sleepLine("12:55:53", "Maintenance Sleep", 28),
	darkWakeLine("13:13:42", timer, 28),
	logLine("13:13:44", "Assertions", "Summary- [System: PrevIdle] Using Batt(Charge: 26)"),
	sleepLine("13:13:44", "Sleep Service Back to Sleep", 26),
	logLine("13:13:47", "Wake Requests", `[process=dasd request=SleepService deltaSecs=919 wakeAt=2026-12-09 13:29:06]`),
	darkWakeLine("13:16:11", maint, 26),
	sleepLine("13:16:17", "Maintenance Sleep", 19),
	darkWakeLine("13:31:25", timer, 19),
	sleepLine("13:31:27", "Sleep Service Back to Sleep", 19),
	darkWakeLine("13:44:37", wifi, 19),
	sleepLine("13:44:42", "Maintenance Sleep", 19),
	logLine("15:19:11", "Wake", "Wake from Deep Idle [CDNVA] : due to "+lidHID+" Using BATT (Charge:19%)"),
	sleepLine("16:02:00", "Clamshell Sleep", 15),
}

func TestRun(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pmset.log")
	if err := os.WriteFile(path, []byte(strings.Join(afternoon, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var got strings.Builder
	if err := run(&got, 24*time.Hour, path); err != nil {
		t.Fatal(err)
	}

	row := func(cells ...string) string {
		return strings.TrimRight(fmt.Sprintf("%-20s  %-10s  %-55s  %s", cells[0], cells[1], cells[2], cells[3]), " ")
	}
	want := strings.Join([]string{
		"Since Tue Dec 8 16:02",
		"",
		row("Time", "Battery", "Event", "Awake"),
		row(strings.Repeat("-", 20), strings.Repeat("-", 10), strings.Repeat("-", 55), strings.Repeat("-", 10)),
		row("Dec 09 12:55", "28%", "Background wake (Wi-Fi/BT)", "5s"),
		row("       13:13", "28% -> 26%", "Background wake (SleepService)", "2s"),
		row("       13:16", "26% -> 19%", "Background wake (maintenance)", "6s"),
		row("       13:31 - 13:44", "19%", "Background wakes x2 (SleepService, Wi-Fi/BT)", "2s-5s each"),
		row("       15:19 - 16:02", "19% -> 15%", "Full wake (lid opened, keyboard/trackpad) -> lid closed", "42m49s"),
		"",
	}, "\n")
	if got.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", got.String(), want)
	}
}

func TestSinceWindow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pmset.log")
	if err := os.WriteFile(path, []byte(strings.Join(afternoon, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	var got strings.Builder
	if err := run(&got, time.Hour, path); err != nil {
		t.Fatal(err)
	}
	// Only the full wake, which runs until the log's last line, ends inside the last hour.
	if s := got.String(); strings.Contains(s, "13:44") || !strings.Contains(s, "15:19 - 16:02") {
		t.Errorf("window of 1h kept the wrong rows:\n%s", s)
	}
}

func TestDarkWakeTurnsFull(t *testing.T) {
	evs, err := parseLog(strings.NewReader(strings.Join([]string{
		darkWakeLine("09:00:00", timer, 50),
		logLine("09:00:03", "Wake", "DarkWake to FullWake from Deep Idle [CDNVA] : due to "+lidHID+" Using BATT (Charge:50%)"),
		sleepLine("09:30:00", "Idle Sleep", 45),
	}, "\n")))
	if err != nil {
		t.Fatal(err)
	}
	cs := cycles(evs, time.Time{})
	if len(cs) != 1 || !cs[0].full || cs[0].end.Sub(cs[0].start) != 30*time.Minute || cs[0].after != 45 {
		t.Errorf("want one 30m full wake ending at 45%%, got %+v", cs)
	}
}

func TestWakeCauses(t *testing.T) {
	for raw, want := range map[string][]string{
		timer:  {"SleepService"},
		maint:  {"maintenance"},
		wifi:   {"Wi-Fi/BT"},
		lidHID: {"lid opened", "keyboard/trackpad"},
		"smc.70070000 wifibt SMC.OutboxNotEmpty bluetooth-pcie/": {"Wi-Fi/BT"},
		"MTP.DOCK.CHANNELS.AP0.IRQ/UserActivity Assertion":       {"user activity"},
		"usb.1234 something-new":                                 {"something-new"},
	} {
		if got := wakeCauses(raw); !slices.Equal(got, want) {
			t.Errorf("wakeCauses(%q) = %q, want %q", raw, got, want)
		}
	}
}
