//go:build !windows

package runner

func currentRunsAsService() bool {
	return false
}

func currentUpdateServiceName() (string, error) { return "", nil }
