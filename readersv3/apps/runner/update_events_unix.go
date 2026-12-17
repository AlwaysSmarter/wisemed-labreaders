//go:build !windows

package runner

import (
	"context"
	"fmt"
	"log"
	"os/exec"
	"time"
)

func writePlatformUpdateEvent(id int, message string) {
	// logger uses the host's logging service, including macOS's system log.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	text := fmt.Sprintf("event=%d %s", id, message)
	if output, err := exec.CommandContext(ctx, "logger", "-t", updateEventSource, "-p", "user."+updateEventPriority(id), text).CombinedOutput(); err != nil {
		log.Printf("app-updates: system log write failed: %v %s; %s", err, output, text)
	}
}
