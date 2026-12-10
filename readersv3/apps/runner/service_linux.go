//go:build linux

package runner

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	"wisemed-labreaders/readersv3/core/config"
)

func installService(cfg *config.Config) error {
	info, err := buildServiceInstallInfo(cfg)
	if err != nil {
		return err
	}
	unitPath := "/etc/systemd/system/" + info.ServiceName + ".service"
	body := fmt.Sprintf(`[Unit]
Description=%s
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
WorkingDirectory=%s
ExecStart=%s -config %s
Restart=on-failure
RestartSec=5
StandardOutput=journal
StandardError=journal

[Install]
WantedBy=multi-user.target
`, info.Description, shellEscape(info.WorkDir), shellEscape(info.Executable), shellEscape(info.ConfigPath))
	if cfg.Analyzer.Protocol == "html-print-formatter" {
		if err := exec.Command("id", "html-print-formatter").Run(); err != nil {
			if out, err := exec.Command("useradd", "--system", "--user-group", "--home-dir", info.WorkDir, "--shell", "/usr/sbin/nologin", "html-print-formatter").CombinedOutput(); err != nil {
				return fmt.Errorf("create Chromium service account: %w: %s", err, out)
			}
		}
		if out, err := exec.Command("chown", "-R", "html-print-formatter:html-print-formatter", info.WorkDir).CombinedOutput(); err != nil {
			return fmt.Errorf("set Chromium service ownership: %w: %s", err, out)
		}
		body = strings.Replace(body, "Type=simple", "Type=simple\nUser=html-print-formatter\nEnvironment="+shellEscape("HOME="+info.WorkDir), 1)
	}
	if cfg.Analyzer.Protocol == "wisemed-ai" {
		if err := exec.Command("id", "wisemed-ai").Run(); err != nil {
			if out, e := exec.Command("useradd", "--system", "--user-group", "--home-dir", info.WorkDir, "--shell", "/usr/sbin/nologin", "wisemed-ai").CombinedOutput(); e != nil {
				return fmt.Errorf("create AI service account: %w: %s", e, out)
			}
		}
		if out, e := exec.Command("chown", "-R", "wisemed-ai:wisemed-ai", info.WorkDir).CombinedOutput(); e != nil {
			return fmt.Errorf("AI service ownership: %w: %s", e, out)
		}
		body = strings.Replace(body, "Type=simple", "Type=simple\nUser=wisemed-ai\nEnvironment="+shellEscape("HOME="+info.WorkDir), 1)
	}
	if cfg.Analyzer.Protocol == "wisemed-cron" {
		if err := exec.Command("id", "wisemed-cron").Run(); err != nil {
			if out, e := exec.Command("useradd", "--system", "--user-group", "--home-dir", info.WorkDir, "--shell", "/usr/sbin/nologin", "wisemed-cron").CombinedOutput(); e != nil {
				return fmt.Errorf("create Cron service account: %w: %s", e, out)
			}
		}
		if out, e := exec.Command("chown", "-R", "wisemed-cron:wisemed-cron", info.WorkDir).CombinedOutput(); e != nil {
			return fmt.Errorf("Cron service ownership: %w: %s", e, out)
		}
		body = strings.Replace(body, "Type=simple", "Type=simple\nUser=wisemed-cron\nEnvironment="+shellEscape("HOME="+info.WorkDir), 1)
	}
	if err := os.WriteFile(unitPath, []byte(body), 0o644); err != nil {
		return fmt.Errorf("write %s: %w. Run as root", unitPath, err)
	}
	commands := [][]string{
		{"systemctl", "daemon-reload"},
		{"systemctl", "enable", "--now", info.ServiceName + ".service"},
	}
	for _, args := range commands {
		cmd := exec.Command(args[0], args[1:]...)
		if output, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("%s failed: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(output)))
		}
	}
	fmt.Printf("Serviciu instalat cu succes: %s\n", info.ServiceName)
	fmt.Printf("Pentru a-l porni: systemctl start %s.service\n", info.ServiceName)
	fmt.Printf("Pentru a-l opri: systemctl stop %s.service\n", info.ServiceName)
	fmt.Printf("Pentru restart: systemctl restart %s.service\n", info.ServiceName)
	fmt.Printf("Status: systemctl status %s.service\n", info.ServiceName)
	return nil
}

func shellEscape(value string) string {
	if value == "" {
		return "\"\""
	}
	return `"` + strings.ReplaceAll(value, `"`, `\"`) + `"`
}
