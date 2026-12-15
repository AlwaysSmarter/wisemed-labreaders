package monitor

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf16"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

func defaultRoots() []string {
	var roots []string
	for _, v := range []string{"ProgramFiles", "ProgramFiles(x86)", "LOCALAPPDATA"} {
		if p := os.Getenv(v); p != "" {
			roots = append(roots, filepath.Join(p, "WiseMED"), filepath.Join(p, "Programs", "WiseMED"))
			if v != "LOCALAPPDATA" {
				roots = append(roots, p)
			}
		}
	}
	for _, root := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
		for _, view := range []uint32{registry.WOW64_64KEY, registry.WOW64_32KEY} {
			k, e := registry.OpenKey(root, `Software\Microsoft\Windows\CurrentVersion\Uninstall`, registry.READ|view)
			if e != nil {
				continue
			}
			names, _ := k.ReadSubKeyNames(-1)
			for _, name := range names {
				sub, e := registry.OpenKey(k, name, registry.READ)
				if e != nil {
					continue
				}
				display, _, _ := sub.GetStringValue("DisplayName")
				if strings.Contains(strings.ToLower(display), "wisemed") {
					loc, _, _ := sub.GetStringValue("InstallLocation")
					if loc != "" {
						roots = append(roots, loc)
					}
				}
				sub.Close()
			}
			k.Close()
		}
	}
	return roots
}
func readServiceManager() (*mgr.Mgr, error) {
	h, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT|windows.SC_MANAGER_ENUMERATE_SERVICE)
	if err != nil {
		return nil, err
	}
	return &mgr.Mgr{Handle: h}, nil
}
func readService(m *mgr.Mgr, name string) (*mgr.Service, error) {
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	h, err := windows.OpenService(m.Handle, p, windows.SERVICE_QUERY_CONFIG|windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return nil, err
	}
	return &mgr.Service{Name: name, Handle: h}, nil
}
func discoverServices(ctx context.Context) ([]App, []string) {
	m, e := readServiceManager()
	if e != nil {
		return nil, []string{e.Error()}
	}
	defer m.Disconnect()
	names, e := m.ListServices()
	if e != nil {
		return nil, []string{e.Error()}
	}
	var out []App
	var warnings []string
	for _, name := range names {
		if ctx.Err() != nil {
			break
		}
		s, e := readService(m, name)
		if e != nil {
			continue
		}
		c, e := s.Config()
		if e != nil {
			s.Close()
			continue
		}
		args, e := windows.DecomposeCommandLine(c.BinaryPathName)
		if e != nil || len(args) == 0 {
			s.Close()
			continue
		}
		exe := args[0]
		cwd := filepath.Dir(exe)
		if knownExecutable(exe) == "" {
			var wrapper struct {
				Executable       string `xml:"executable"`
				Arguments        string `xml:"arguments"`
				WorkingDirectory string `xml:"workingdirectory"`
			}
			base := strings.TrimSuffix(exe, filepath.Ext(exe))
			b, err := os.ReadFile(base + ".xml")
			if err != nil {
				b, err = os.ReadFile(strings.TrimSuffix(base, "-winsw") + ".xml")
			}
			if err != nil || xml.Unmarshal(b, &wrapper) != nil {
				s.Close()
				continue
			}
			exe = strings.ReplaceAll(wrapper.Executable, "%BASE%", cwd)
			if !filepath.IsAbs(exe) {
				exe = filepath.Join(cwd, exe)
			}
			if wrapper.WorkingDirectory != "" {
				cwd = strings.ReplaceAll(wrapper.WorkingDirectory, "%BASE%", cwd)
			}
			args, _ = windows.DecomposeCommandLine(strings.ReplaceAll(wrapper.Arguments, "%BASE%", filepath.Dir(args[0])))
		}
		a, ok := readApp(exe, ConfigFromArgs(args, cwd))
		if !ok {
			s.Close()
			continue
		}
		status, err := s.Query()
		s.Close()
		ref := &Service{Name: name, Domain: "system", Known: err == nil, Running: status.State == svc.Running}
		if err != nil {
			ref.Error = err.Error()
			warnings = append(warnings, err.Error())
		} else if status.State != svc.Stopped && status.State != svc.Running {
			ref.Known = false
			ref.Error = "Tranziție serviciu în curs"
		}
		a.Service = ref
		out = append(out, a)
	}
	return out, warnings
}
func psquote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
func encodedPS(s string) string {
	u := utf16.Encode([]rune(s))
	b := make([]byte, len(u)*2)
	for i, v := range u {
		binary.LittleEndian.PutUint16(b[i*2:], v)
	}
	return base64.StdEncoding.EncodeToString(b)
}
func controlService(ctx context.Context, s Service, action string) error {
	verb := map[string]string{"start": "Start-Service", "stop": "Stop-Service", "restart": "Restart-Service"}[action]
	if verb == "" {
		return fmt.Errorf("comandă invalidă")
	}
	script := "$ErrorActionPreference='Stop'; try { " + verb + " -Name " + psquote(s.Name) + " -ErrorAction Stop; exit 0 } catch { exit 1 }"
	// The UAC prompt is restricted to this named service operation; the tray stays unelevated.
	outer := "$p=Start-Process -FilePath powershell.exe -Verb RunAs -Wait -PassThru -ArgumentList '-NoProfile','-NonInteractive','-EncodedCommand'," + psquote(encodedPS(script)) + "; exit $p.ExitCode"
	_, err := command(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-EncodedCommand", encodedPS(outer))
	if err != nil {
		return err
	}
	m, err := readServiceManager()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	service, err := readService(m, s.Name)
	if err != nil {
		return err
	}
	defer service.Close()
	expected := svc.Running
	if action == "stop" {
		expected = svc.Stopped
	}
	for {
		status, e := service.Query()
		if e != nil {
			return e
		}
		if status.State == expected {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
}
func OpenURL(ctx context.Context, url string) error {
	_, err := command(ctx, "rundll32.exe", "url.dll,FileProtocolHandler", url)
	return err
}

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

func AutostartEnabled() bool {
	k, e := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if e != nil {
		return false
	}
	defer k.Close()
	v, _, e := k.GetStringValue("WiseMED Monitor")
	return e == nil && v != ""
}
func SetAutostart(enabled bool, configPath string) error {
	k, _, e := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if e != nil {
		return e
	}
	defer k.Close()
	if !enabled {
		e = k.DeleteValue("WiseMED Monitor")
		if e == registry.ErrNotExist {
			return nil
		}
		return e
	}
	exe, e := os.Executable()
	if e != nil {
		return e
	}
	return k.SetStringValue("WiseMED Monitor", windows.EscapeArg(exe)+" -config "+windows.EscapeArg(configPath))
}
