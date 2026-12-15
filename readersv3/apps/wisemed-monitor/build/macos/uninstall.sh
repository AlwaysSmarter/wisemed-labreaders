#!/bin/bash
set -euo pipefail
launchctl bootout "gui/$(id -u)/eu.wisemed.monitor" >/dev/null 2>&1 || true
rm -f "$HOME/Library/LaunchAgents/eu.wisemed.monitor.plist"
printf 'Închide monitorul prin Exit și mută /Applications/WiseMED Monitor.app în Coș. Configurația personală este păstrată.\n'
