#!/usr/bin/env bash
set -euo pipefail

APP_ID="wisemed-cron"
BUNDLE_ID="eu.wisemed.readersv3.wisemed.cron"

sudo launchctl bootout system "/Library/LaunchDaemons/${BUNDLE_ID}.plist" >/dev/null 2>&1 || true
sudo rm -f "/Library/LaunchDaemons/${BUNDLE_ID}.plist"
sudo rm -rf "/usr/local/${APP_ID}"
