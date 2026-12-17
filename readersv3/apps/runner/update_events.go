package runner

import "fmt"

const updateEventSource = "WiseMED-Updates"

// Keep IDs within EventCreate's supported range (1–1000).
const (
	updateAvailable = 100 + iota
	updateDownloadSkipped
	updateDownloadStarted
	updateDownloaded
	updateInstalling
	updateInstalled
	updateFailed
	updateInstallDeferred
	updateCheckStarted
	updateNoNewVersion
	updateCheckSkipped
	serviceStopTimedOut
)

// The platform sink is best-effort: journal access must never prevent an update.
var emitUpdateEvent = writePlatformUpdateEvent

func logUpdateEvent(appID string, id int, format string, args ...any) {
	emitUpdateEvent(id, updateEventMessage(appID, fmt.Sprintf(format, args...)))
}

func updateEventMessage(appID, message string) string {
	return fmt.Sprintf("%s: %s", appID, message)
}

func updateEventPriority(id int) string {
	if id == updateFailed || id == serviceStopTimedOut {
		return "err"
	}
	if id == updateDownloadSkipped || id == updateInstallDeferred {
		return "warning"
	}
	return "info"
}
