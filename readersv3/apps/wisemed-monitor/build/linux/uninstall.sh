#!/usr/bin/env bash
set -euo pipefail
DEST="${XDG_DATA_HOME:-$HOME/.local/share}/WiseMED/wisemed-monitor"
rm -f "${XDG_CONFIG_HOME:-$HOME/.config}/autostart/wisemed-monitor.desktop"
rm -f "${XDG_DATA_HOME:-$HOME/.local/share}/applications/wisemed-monitor.desktop"
rm -f "$DEST/wisemed-monitor" "$DEST/wisemed-monitor.png" "$DEST/deployments/config.install.yaml"
printf 'Executabilul și pornirea automată au fost eliminate. Configurația personală este păstrată.\n'
