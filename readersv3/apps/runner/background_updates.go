package runner

import (
	"context"
	"errors"
	"log"
	"wisemed-labreaders/readersv3/core/config"
	"wisemed-labreaders/readersv3/core/module"
	"wisemed-labreaders/readersv3/modules/builtin"
)

// Every runner application gets the same scheduled/manual coordinator, without
// delaying module startup on an update-server request.
func registerRunnerModules(reg *module.Registry, opts RunOptions) {
	builtin.RegisterAll(reg)
	reg.Register("runner-updates", NewScheduledUpdates)
}

type backgroundUpdates struct {
	opts  RunOptions
	cfg   *config.Config
	check func() error
}

func (b *backgroundUpdates) ID() string { return "runner-startup-updates" }
func (b *backgroundUpdates) Init(rt module.Runtime) error {
	var e error
	b.cfg, e = config.Load(rt.ConfigPath())
	return e
}
func (b *backgroundUpdates) Start(ctx context.Context) error {
	if e := ctx.Err(); e != nil {
		return nil
	}
	check := b.check
	if check == nil {
		check = func() error { return checkForUpdates(b.cfg, b.opts) }
	}
	err := check()
	if errors.Is(err, errUpdateStarted) {
		if currentRunsAsService() {
			// The independent updater stops us through SCM (including WinSW).
			<-ctx.Done()
		}
		return nil
	} // runtime drains and exits for updater
	if err != nil {
		log.Printf("app-updates: background startup check: %v", err)
	}
	<-ctx.Done()
	return nil
}
