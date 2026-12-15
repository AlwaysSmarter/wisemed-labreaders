package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func monitorBuildEnv(goos, arch string) ([]string, error) {
	if goos != "darwin" {
		return []string{"CGO_ENABLED=0"}, nil
	}
	env := []string{"CGO_ENABLED=1"}
	if runtime.GOOS == "darwin" {
		return env, nil
	}
	cc := os.Getenv("WISEMED_DARWIN_CC_" + strings.ToUpper(arch))
	if cc == "" {
		cc = map[string]string{"amd64": "o64-clang", "arm64": "oa64-clang"}[arch]
	}
	if lookPath(cc) == "" {
		return nil, fmt.Errorf("wisemed-monitor macOS necesită Cocoa: compilați pe un worker macOS sau instalați osxcross și setați WISEMED_DARWIN_CC_%s", strings.ToUpper(arch))
	}
	return append(env, "CC="+cc), nil
}

func writeMonitorScaffolding(root string, app appInfo) error {
	base := filepath.Join(root, "apps", app.ID, "build")
	for path, body := range map[string]string{
		"build-linux.sh": appBuildShell(app), "build-macos.sh": appBuildMacShell(app), "build-windows.ps1": appBuildWindowsPS(app),
		"windows/build-installer.ps1": appPackageWindowsPS(app), "windows/build-installer.cmd": appPackageWindowsCMD(),
		"linux/build-installer.sh": appPackageLinuxShell(app), "macos/build-installer.sh": appPackageMacShell(app),
		"linux/install.sh": monitorLinuxInstall, "linux/uninstall.sh": monitorLinuxUninstall,
		"macos/uninstall.sh": monitorMacUninstall,
	} {
		if err := writeFile(filepath.Join(base, path), body); err != nil {
			return err
		}
	}
	return nil
}

func packageMonitor(root string, m runtimeManifest) (artifactInfo, error) {
	work := filepath.Join(root, "dist", m.Target, m.App.ID, "desktop-package")
	if err := os.RemoveAll(work); err != nil {
		return artifactInfo{}, err
	}
	if err := os.MkdirAll(work, 0755); err != nil {
		return artifactInfo{}, err
	}
	outDir := filepath.Join(root, "dist", "installers")
	if err := os.MkdirAll(outDir, 0755); err != nil {
		return artifactInfo{}, err
	}
	name := fmt.Sprintf("wisemed-monitor-%s-%s", m.PackageVersion, m.Target)
	var output string
	if m.GOOS == "darwin" {
		contents := filepath.Join(work, "rootfs", "Applications", "WiseMED Monitor.app", "Contents")
		if err := copyRuntimePayload(m, filepath.Join(contents, "MacOS")); err != nil {
			return artifactInfo{}, err
		}
		if err := copyFile(filepath.Join(root, "resources/app-icons/icns/wisemed-monitor.icns"), filepath.Join(contents, "Resources", "wisemed-monitor.icns"), 0644); err != nil {
			return artifactInfo{}, err
		}
		plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict><key>CFBundleName</key><string>WiseMED Monitor</string><key>CFBundleIdentifier</key><string>eu.wisemed.monitor</string><key>CFBundleExecutable</key><string>wisemed-monitor</string><key>CFBundlePackageType</key><string>APPL</string><key>CFBundleShortVersionString</key><string>%s</string><key>CFBundleVersion</key><string>%s</string><key>CFBundleIconFile</key><string>wisemed-monitor.icns</string><key>LSUIElement</key><true/><key>NSHighResolutionCapable</key><true/></dict></plist>`, m.PackageVersion, m.PackageVersion)
		if err := writeFile(filepath.Join(contents, "Info.plist"), plist); err != nil {
			return artifactInfo{}, err
		}
		// Cross-build workers can still distribute a valid app bundle without pkgbuild.
		if lookPath("pkgbuild") == "" {
			output = filepath.Join(outDir, name+".app.zip")
			if _, _, err := zipRuntimePayload(filepath.Join(work, "rootfs", "Applications"), output); err != nil {
				return artifactInfo{}, err
			}
		} else {
			output = filepath.Join(outDir, name+".pkg")
			if err := runCommand(work, nil, "pkgbuild", "--root", filepath.Join(work, "rootfs"), "--identifier", "eu.wisemed.monitor", "--version", m.PackageVersion, "--install-location", "/", output); err != nil {
				return artifactInfo{}, err
			}
		}
	} else if m.GOOS == "linux" {
		stage := filepath.Join(work, name)
		if err := copyRuntimePayload(m, filepath.Join(stage, "runtime")); err != nil {
			return artifactInfo{}, err
		}
		if err := copyFile(filepath.Join(root, "resources/app-icons/png/wisemed-monitor.png"), filepath.Join(stage, "runtime", "wisemed-monitor.png"), 0644); err != nil {
			return artifactInfo{}, err
		}
		if err := writeFile(filepath.Join(stage, "install.sh"), monitorLinuxInstall); err != nil {
			return artifactInfo{}, err
		}
		if err := writeFile(filepath.Join(stage, "uninstall.sh"), monitorLinuxUninstall); err != nil {
			return artifactInfo{}, err
		}
		output = filepath.Join(outDir, name+".tar.gz")
		if err := runCommand(work, nil, "tar", "-czf", output, name); err != nil {
			return artifactInfo{}, err
		}
	} else {
		return artifactInfo{}, fmt.Errorf("unsupported desktop package target: %s", m.GOOS)
	}
	checksum, size, err := checksumFile(output)
	if err != nil {
		return artifactInfo{}, err
	}
	return artifactInfo{Kind: "installer", FileName: filepath.Base(output), Path: output, ChecksumSHA256: checksum, Size: size}, nil
}

const monitorLinuxInstall = `#!/usr/bin/env bash
set -euo pipefail
SOURCE="$(cd "$(dirname "$0")" && pwd)"
DEST="${XDG_DATA_HOME:-$HOME/.local/share}/WiseMED/wisemed-monitor"
APPS="${XDG_DATA_HOME:-$HOME/.local/share}/applications"
mkdir -p "$DEST" "$APPS"
cp -R "$SOURCE/runtime/." "$DEST/"
chmod +x "$DEST/wisemed-monitor"
# Escape desktop-entry reserved characters, including field-code percent signs.
EXE=$(printf '%s' "$DEST/wisemed-monitor" | sed 's/\\/\\\\/g;s/"/\\"/g;s/[$` + "`" + `]/\\&/g;s/%/%%/g')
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
`

const monitorLinuxUninstall = `#!/usr/bin/env bash
set -euo pipefail
DEST="${XDG_DATA_HOME:-$HOME/.local/share}/WiseMED/wisemed-monitor"
rm -f "${XDG_CONFIG_HOME:-$HOME/.config}/autostart/wisemed-monitor.desktop"
rm -f "${XDG_DATA_HOME:-$HOME/.local/share}/applications/wisemed-monitor.desktop"
rm -f "$DEST/wisemed-monitor" "$DEST/wisemed-monitor.png" "$DEST/deployments/config.install.yaml"
printf 'Executabilul și pornirea automată au fost eliminate. Configurația personală este păstrată.\n'
`

const monitorMacUninstall = `#!/bin/bash
set -euo pipefail
launchctl bootout "gui/$(id -u)/eu.wisemed.monitor" >/dev/null 2>&1 || true
rm -f "$HOME/Library/LaunchAgents/eu.wisemed.monitor.plist"
printf 'Închide monitorul prin Exit și mută /Applications/WiseMED Monitor.app în Coș. Configurația personală este păstrată.\n'
`
