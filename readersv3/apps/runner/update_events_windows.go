//go:build windows

package runner

import (
	"log"
	"sync"

	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc/eventlog"
)

var updateEventSourceOnce sync.Once

func writePlatformUpdateEvent(id int, message string) {
	updateEventSourceOnce.Do(func() {
		key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\EventLog\Application\`+updateEventSource, registry.QUERY_VALUE)
		if err == nil {
			key.Close()
			return
		}
		if err := eventlog.InstallAsEventCreate(updateEventSource, eventlog.Info|eventlog.Warning|eventlog.Error); err != nil {
			log.Printf("app-updates: register Application event source (requires administrator on first run): %v", err)
		}
	})
	journal, err := eventlog.Open(updateEventSource)
	if err == nil {
		defer journal.Close()
		switch updateEventPriority(id) {
		case "err":
			err = journal.Error(uint32(id), message)
		case "warning":
			err = journal.Warning(uint32(id), message)
		default:
			err = journal.Info(uint32(id), message)
		}
	}
	if err != nil {
		log.Printf("app-updates: Event Viewer write failed: %v; event=%d %s", err, id, message)
	}
}
