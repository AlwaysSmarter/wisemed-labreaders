//go:build !windows

package runner

import "sync"

var unixServiceOnce sync.Once
var detectedUnixService unixUpdateService
var unixServiceErr error

func currentUnixUpdateService() (unixUpdateService, error) {
	unixServiceOnce.Do(func() { detectedUnixService, unixServiceErr = detectUnixUpdateService() })
	return detectedUnixService, unixServiceErr
}
func currentRunsAsService() bool {
	service, _ := currentUnixUpdateService()
	return service.kind != ""
}
func currentUpdateServiceName() (string, error) {
	service, err := currentUnixUpdateService()
	return service.name, err
}
