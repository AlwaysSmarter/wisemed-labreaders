//go:build windows

package runner

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

var updateServiceOnce sync.Once
var updateServiceName string
var updateServiceNameMu sync.Mutex
var updateServicePID uint32

var lookupUpdateServiceName = lookupWindowsServiceName
var updateServiceErr error
var updateServiceDetected bool

// Resolve the SCM identity, not a name derived from mutable reader settings.
// WinSW runs the application as its child, so IsWindowsService alone misses it.
func detectUpdateService() {
	native, err := svc.IsWindowsService()
	if err != nil {
		updateServiceErr = err
		return
	}
	pid := uint32(os.Getpid())
	wrapped := false
	if !native {
		snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
		if err != nil {
			updateServiceErr = err
			return
		}
		defer windows.CloseHandle(snapshot)
		var entry windows.ProcessEntry32
		entry.Size = uint32(unsafe.Sizeof(entry))
		parent := uint32(0)
		names := map[uint32]string{}
		for err := windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
			names[entry.ProcessID] = windows.UTF16ToString(entry.ExeFile[:])
			if entry.ProcessID == pid {
				parent = entry.ParentProcessID
			}
		}
		wrapped = strings.HasSuffix(strings.ToLower(names[parent]), "-winsw.exe")
		if !wrapped {
			return
		}
		pid = parent
	}
	updateServiceDetected = native || wrapped
	updateServicePID = pid
	// Do not query SCM here: Run calls us before the native service dispatcher
	// has registered. A transient missing PID must not be cached for its lifetime.
}

func lookupWindowsServiceName(pid uint32) (string, error) {
	handle, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT|windows.SC_MANAGER_ENUMERATE_SERVICE)
	if err != nil {
		return "", err
	}
	m := &mgr.Mgr{Handle: handle}
	defer m.Disconnect()
	names, err := m.ListServices()
	if err != nil {
		return "", err
	}
	for _, name := range names {
		// Query-only access also works for services with restricted control ACLs.
		handle, err := windows.OpenService(m.Handle, windows.StringToUTF16Ptr(name), windows.SERVICE_QUERY_STATUS)
		if err != nil {
			continue
		}
		service := &mgr.Service{Name: name, Handle: handle}
		status, err := service.Query()
		service.Close()
		if err == nil && status.ProcessId == pid {
			return name, nil
		}
	}
	return "", fmt.Errorf("cannot resolve Windows service for PID %d", pid)
}

func currentRunsAsService() bool {
	updateServiceOnce.Do(detectUpdateService)
	return updateServiceDetected
}

func currentUpdateServiceName() (string, error) {
	updateServiceOnce.Do(detectUpdateService)
	if updateServiceErr != nil || !updateServiceDetected {
		return "", updateServiceErr
	}
	updateServiceNameMu.Lock()
	defer updateServiceNameMu.Unlock()
	if updateServiceName != "" {
		return updateServiceName, nil
	}
	name, err := lookupUpdateServiceName(updateServicePID)
	if err != nil {
		return "", err // Retry on the next apply; never cache a lookup failure.
	}
	updateServiceName = name
	return name, nil
}

// Execute receives the installed SCM name as its first argument. It is not
// derived from the display name or from mutable reader configuration.
func rememberNativeServiceName(args []string) {
	if len(args) == 0 || strings.TrimSpace(args[0]) == "" {
		return
	}
	updateServiceNameMu.Lock()
	defer updateServiceNameMu.Unlock()
	updateServiceName = args[0]
}
