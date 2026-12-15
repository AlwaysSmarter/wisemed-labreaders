#!/usr/bin/env bash
set -euo pipefail
SOURCE="$(cd "$(dirname "$0")" && pwd)"
DEST="${XDG_DATA_HOME:-$HOME/.local/share}/WiseMED/wisemed-monitor"
APPS="${XDG_DATA_HOME:-$HOME/.local/share}/applications"
mkdir -p "$DEST" "$APPS"
cp -R "$SOURCE/runtime/." "$DEST/"
chmod +x "$DEST/wisemed-monitor"
# Escape desktop-entry reserved characters, including field-code percent signs.
EXE=$(printf '%s' "$DEST/wisemed-monitor" | sed 's/\\/\\\\/g;s/"/\\"/g;s/[$`]/\\&/g;s/%/%%/g')
cat > "$APPS/wisemed-monitor.desktop" <<EOF
[Desktop Entry]
Type=Application
Name=WiseMED Monitor
Exec="$EXE"
Icon=$DEST/wisemed-monitor.png
Terminal=false
Categories=Utility;
EOF
printf 'Instalat în %s. Deschide WiseMED Monitor din meniul de aplicații. Pornirea automată se activează în Configurare.\n' "$DEST"
