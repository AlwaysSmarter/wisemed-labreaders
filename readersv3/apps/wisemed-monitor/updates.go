package main

import (
	"context"
	"log"

	"fyne.io/systray"
	"wisemed-labreaders/readersv3/apps/runner"
)

func (a *application) runUpdates() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-a.done:
			cancel()
		case <-ctx.Done():
		}
	}()
	if err := a.updater.Start(ctx); err != nil {
		log.Printf("updates: %v", err)
	}
	// The coordinator returns before cancellation only after installer handoff.
	if ctx.Err() == nil {
		systray.Quit()
	}
}
func (a *application) checkUpdates() {
	a.mu.Lock()
	if a.settings.Modules.Updates.APIKey == "" {
		a.updateStatus = "Neconfigurat: adaugă cheia de acces la serverul de actualizări. Nicio cerere nu a fost trimisă."
		a.mu.Unlock()
		return
	}
	a.mu.Unlock()
	if a.updater != nil {
		if err := a.updater.RequestUpdate("check"); err != nil {
			a.mu.Lock()
			a.updateStatus = err.Error()
			a.mu.Unlock()
		}
	}
}
func (a *application) initializeUpdates() {
	a.updater = runner.NewUpdateCoordinator(a.configPath, "wisemed-monitor")
}
