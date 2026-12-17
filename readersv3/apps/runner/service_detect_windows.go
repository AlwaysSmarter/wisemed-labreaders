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
	m, err := mgr.Connect()
	if err != nil {
		updateServiceErr = err
		return
	}
	defer m.Disconnect()
	names, err := m.ListServices()
	if err != nil {
		updateServiceErr = err
		return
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
			updateServiceName = name
			return
		}
	}
	updateServiceErr = fmt.Errorf("cannot resolve Windows service for PID %d", pid)
}

func currentRunsAsService() bool {
	updateServiceOnce.Do(detectUpdateService)
	return updateServiceDetected
}

func currentUpdateServiceName() (string, error) {
	updateServiceOnce.Do(detectUpdateService)
	return updateServiceName, updateServiceErr
}
