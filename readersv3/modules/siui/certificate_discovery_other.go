//go:build !windows

package siui

func discoveryCertificates(cfg settings) ([]Certificate, error) {
	return configuredCertificates(cfg)
}
