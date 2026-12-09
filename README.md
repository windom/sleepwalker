# sleepwalker

Where did my battery go overnight? `sleepwalker` reads `pmset -g log` and
shows when your Mac woke, why, how long it stayed up and what it cost.

```
Time                 ┊ Battery      ┊ Event                                                    ┊ Awake
┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┊┈┈┈┈┈┈┈┈┈┈┈┈┈┈┊┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┈┊┈┈┈┈┈┈┈┈┈┈┈
Dec 09 13:31 - 15:18 ┊ 19%          ┊ Background wakes 8 (Apple Intelligence, Wi-Fi/BT,        ┊ 2s-6s each
                     ┊              ┊ powerd check)                                            ┊
       15:19 - 15:51 ┊ 19% ↘ 14%    ┊ Full wake (lid opened, keyboard/trackpad) → lid closed   ┊ 31m56s
       16:13 - 17:16 ┊ 45% ↗ 91% AC ┊ Background wake (Wi-Fi/BT)                               ┊ 1h02m
                     ┊              ┊ Kept awake by media analysis 1h00m,                      ┊
                     ┊              ┊ nand_task_scheduler 11m01s, findmydeviced 2m00s, +5 more ┊
```

Quiet stretches where the charge held fold into one row; every change in
charge gets its own.

## Install

macOS only. Needs Go 1.27.

```bash
go install github.com/windom/sleepwalker@latest
```

## Run

```bash
sleepwalker                       # the last 24 hours
sleepwalker -since 8h
sleepwalker -file saved-pmset.log # a log saved earlier, read as of its last line
```

Colors only show on a terminal. Set `NO_COLOR` to turn them off.
