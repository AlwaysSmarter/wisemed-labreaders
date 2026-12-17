package runner

import "strings"

// Preserve standalone/background flags, but anchor config to its absolute path
// and do not replay one-shot setup/service-install operations after an update.
func updateRestartArgs(args []string, configPath string) []string {
	out := []string{"-config", configPath}
	for i := 0; i < len(args); i++ {
		flag := strings.TrimLeft(args[i], "-")
		if flag == "config" {
			i++
			continue
		}
		if strings.HasPrefix(flag, "config=") || flag == "installservice" || flag == "reconfigure" || strings.HasPrefix(flag, "installservice=") || strings.HasPrefix(flag, "reconfigure=") {
			continue
		}
		out = append(out, args[i])
	}
	return out
}

// Quote the Windows CRT command line that Start-Process passes to the binary.
func windowsRestartCommandLine(args []string) string {
	var out []string
	for _, arg := range args {
		var b strings.Builder
		b.WriteByte('"')
		slashes := 0
		for _, char := range arg {
			if char == '\\' {
				slashes++
				continue
			}
			if char == '"' {
				b.WriteString(strings.Repeat("\\", slashes*2+1))
			} else {
				b.WriteString(strings.Repeat("\\", slashes))
			}
			slashes = 0
			b.WriteRune(char)
		}
		b.WriteString(strings.Repeat("\\", slashes*2))
		b.WriteByte('"')
		out = append(out, b.String())
	}
	return strings.Join(out, " ")
}
