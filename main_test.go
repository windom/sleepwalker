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

	fastPass   = `process=dasd request=SleepService deltaSecs=996 wakeAt=2026-12-09 13:13:42 info="com.apple.dasd:501:com.apple.intelligenceplatform.IntelligencePlatformCore.Pipeline.FastPass"`
	cspn       = `process=powerd request=CSPNEvaluation deltaSecs=147 wakeAt=2026-12-09 13:16:11`
	dhcp       = `process=mDNSResponder request=Maintenance deltaSecs=6477 wakeAt=2026-12-09 13:54:04 info="DHCP lease renewal"`
	travelTime = `process=powerd request=UserWake deltaSecs=15306 wakeAt=2026-12-09 16:21:14 info="com.apple.alarm.user-invisible-com.apple.calaccessd.travelEngine.periodicRefreshTimer,938"`
)

// requestsLine lists pending wake requests; star picks the one the timer is set for.
func requestsLine(clock string, star int, reqs ...string) string {
	var b strings.Builder
	for i, r := range reqs {
		if i == star {
			r = "*" + r
		}
		fmt.Fprintf(&b, "[%s] ", r)
	}
	return logLine(clock, "Wake Requests", b.String())
}

// The afternoon the battery fell from 28% to 19% with the lid closed.
var afternoon = []string{
	"PM ASL data store: /var/log/powermanagement",
	darkWakeLine("12:55:48", wifi, 28),
	sleepLine("12:55:53", "Maintenance Sleep", 28),
	requestsLine("12:55:56", 0, fastPass, dhcp),
	darkWakeLine("13:13:42", timer, 28),
	logLine("13:13:44", "Assertions", "Summary- [System: PrevIdle] Using Batt(Charge: 26)"),
	sleepLine("13:13:44", "Sleep Service Back to Sleep", 26),
	requestsLine("13:13:47", 1, fastPass, cspn, dhcp),
	darkWakeLine("13:16:11", maint, 26),
	sleepLine("13:16:17", "Maintenance Sleep", 19),
	// No request list before the next timer wake: it falls back to the timer's kind.
	darkWakeLine("13:31:25", timer, 19),
	sleepLine("13:31:27", "Sleep Service Back to Sleep", 19),
	// Wi-Fi woke it before the starred job's timer fired.
	requestsLine("13:31:30", 0, travelTime, dhcp),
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
		row("       13:13", "28% -> 26%", "Background wake (Apple Intelligence)", "2s"),
		row("       13:16", "26% -> 19%", "Background wake (powerd check)", "6s"),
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
	for _, tc := range []struct {
		raw, job string
		want     []string
	}{
		{timer, "", []string{"SleepService"}},
		{timer, "Apple Intelligence", []string{"Apple Intelligence"}},
		{maint, "", []string{"maintenance"}},
		{maint, "powerd check", []string{"powerd check"}},
		{wifi, "Apple Intelligence", []string{"Wi-Fi/BT"}},
		{lidHID, "", []string{"lid opened", "keyboard/trackpad"}},
		{"smc.70070000 wifibt SMC.OutboxNotEmpty bluetooth-pcie/", "", []string{"Wi-Fi/BT"}},
		{"MTP.DOCK.CHANNELS.AP0.IRQ/UserActivity Assertion", "", []string{"user activity"}},
		{"usb.1234 something-new", "", []string{"something-new"}},
	} {
		if got := wakeCauses(tc.raw, tc.job); !slices.Equal(got, tc.want) {
			t.Errorf("wakeCauses(%q, %q) = %q, want %q", tc.raw, tc.job, got, tc.want)
		}
	}
}

func TestNextJob(t *testing.T) {
	for _, tc := range []struct{ starred, want string }{
		{fastPass, "Apple Intelligence"},
		{cspn, "powerd check"},
		{dhcp, "DHCP renewal"},
		{travelTime, "calendar travel time"},
		{`process=PowerUIAgent request=Maintenance deltaSecs=898 wakeAt=2026-12-06 20:34:55 info="com.apple.obc"`, "optimized charging"},
		{`process=dasd request=SleepService deltaSecs=900 wakeAt=2026-12-06 20:34:55 info="com.apple.dasd:0:com.apple.bluetooth.CBMetrics"`, "bluetooth.CBMetrics"},
		{`process=powerd request=TCPKATurnOff deltaSecs=310149 wakeAt=2026-12-13 02:15:16`, "powerd TCPKATurnOff"},
	} {
		msg := "[" + dhcp + "] [*" + tc.starred + "]"
		if got := nextJob(msg); got != tc.want {
			t.Errorf("nextJob(%q) = %q, want %q", tc.starred, got, tc.want)
		}
	}
	if got := nextJob("[" + fastPass + "]"); got != "" {
		t.Errorf("nextJob with nothing starred = %q, want empty", got)
	}
}
