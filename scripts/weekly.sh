#!/usr/bin/env bash
# Refreshes the list of models to test every Monday at 10:00 and sends a desktop
# notification. If the computer is off then, it runs soon after you next log in.
# Nothing is downloaded until you choose a model.
#
#   scripts/weekly.sh          turn the schedule on
#   scripts/weekly.sh status   show when it last ran and runs next
#   scripts/weekly.sh off      turn it off
set -euo pipefail

units=${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user
name=joypad-weekly
when=${WHEN:-Mon 10:00}   # any systemd calendar time, for example WHEN="Sat 09:00"

case ${1:-on} in
on)
  app=$(command -v joypad) || { echo "weekly: install the app first with scripts/setup.sh" >&2; exit 1; }
  systemd-analyze calendar "$when" >/dev/null
  mkdir -p "$units"
  cat > "$units/$name.service" <<EOF
[Unit]
Description=Find this week's models to test
StartLimitIntervalSec=3h
StartLimitBurst=6

[Service]
Type=oneshot
ExecStart="$app" weekly --notify
# Offline, for example right after waking up: try again later.
Restart=on-failure
RestartSec=10min
EOF
  cat > "$units/$name.timer" <<EOF
[Unit]
Description=Find this week's models to test

[Timer]
OnCalendar=$when
Persistent=true

[Install]
WantedBy=timers.target
EOF
  systemctl --user daemon-reload
  systemctl --user enable --quiet "$name.timer"
  systemctl --user restart "$name.timer"
  systemctl --user list-timers "$name.timer" --no-pager | head -2
  ;;
status)
  systemctl --user list-timers "$name.timer" --all --no-pager | head -2
  journalctl --user -u "$name.service" -n 15 --no-pager -o cat
  ;;
off)
  systemctl --user disable --now --quiet "$name.timer" 2>/dev/null || true
  rm -f "$units/$name.service" "$units/$name.timer"
  systemctl --user daemon-reload
  echo "The weekly schedule is off."
  ;;
*)
  sed -n '2,8p' "$0" | sed 's/^# \{0,1\}//' >&2
  exit 1
  ;;
esac
