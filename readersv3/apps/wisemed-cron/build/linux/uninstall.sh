#!/usr/bin/env bash
set -euo pipefail

APP_ID="wisemed-cron"
SERVICE_NAME="wisemed-cron"

sudo systemctl disable --now "${SERVICE_NAME}.service" || true
sudo rm -f "/usr/lib/systemd/system/${SERVICE_NAME}.service"
sudo systemctl daemon-reload
sudo rm -f "/usr/local/bin/${APP_ID}"
echo "Runtime data preserved in /opt/${APP_ID}"
