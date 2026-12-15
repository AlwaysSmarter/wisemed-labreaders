#!/usr/bin/env bash
# Isolated fallback for hosts with a broken/missing native NSIS installation.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/../../../.." && pwd)"
VERSION="${1:-1.0.0}"
TARGET="${2:-windows-amd64}"
docker build -t wisemed-monitor-nsis-builder - < "$ROOT/apps/wisemed-monitor/build/windows/Dockerfile.nsis"
WRAPPER_DIR="$(mktemp -d)"
trap 'rm -rf "$WRAPPER_DIR"' EXIT
cat > "$WRAPPER_DIR/makensis" <<'SH'
#!/usr/bin/env bash
set -euo pipefail
exec docker run --rm -v "$WISEMED_MONITOR_BUILD_ROOT/dist:$WISEMED_MONITOR_BUILD_ROOT/dist" -v "$WISEMED_MONITOR_BUILD_ROOT/installer:$WISEMED_MONITOR_BUILD_ROOT/installer:ro" -v "$WISEMED_MONITOR_BUILD_ROOT/resources/app-icons:$WISEMED_MONITOR_BUILD_ROOT/resources/app-icons:ro" -w "$PWD" wisemed-monitor-nsis-builder "$@"
SH
chmod +x "$WRAPPER_DIR/makensis"
export WISEMED_MONITOR_BUILD_ROOT="$ROOT"
export PATH="$WRAPPER_DIR:$PATH"
cd "$ROOT"
go run ./tools/releasectl release --app wisemed-monitor --target "$TARGET" --version "$VERSION" --json
