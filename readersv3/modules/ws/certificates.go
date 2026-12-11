package ws

import (
	"context"
	"errors"
	"net/url"
	"sync"
	"time"
	"wisemed-labreaders/readersv3/core/module"
	"wisemed-labreaders/readersv3/shared/apibridge"
)

// CertificateProvider owns persistent configuration; the WS module owns transports.
type CertificateProvider interface {
	CertificateProfiles() map[string]map[string]interface{}
	CertificatePresence() map[string]bool
	SaveCertificateWSS(string, map[string]interface{}) error
}
type certificateConnection struct {
	client *Module
	cancel context.CancelFunc
	done   chan struct{}
}
type certificateConnections struct {
	sync.Mutex
	items map[string]*certificateConnection
}
type certificateRuntime struct {
	module.Runtime
	settings map[string]interface{}
}

func (r certificateRuntime) RegisterService(string, interface{}) {}
func (r certificateRuntime) ModuleSettings(id string) map[string]interface{} {
	if id == "wisemed-ws" {
		return r.settings
	}
	return r.Runtime.ModuleSettings(id)
}
func (m *Module) certificateProvider() CertificateProvider {
	svc, _ := m.rt.Service("siui-certificate-profiles")
	p, _ := svc.(CertificateProvider)
	return p
}
func (m *Module) CertificateClient(key string) (*Module, error) {
	p := m.certificateProvider()
	if p == nil {
		return nil, errors.New("certificate profiles unavailable")
	}
	settings, ok := p.CertificateProfiles()[key]
	if !ok {
		return nil, errors.New("unknown certificate profile")
	}
	m.certificates.Lock()
	defer m.certificates.Unlock()
	if m.certificates.items == nil {
		m.certificates.items = map[string]*certificateConnection{}
	}
	if c := m.certificates.items[key]; c != nil {
		return c.client, nil
	}
	c := &Module{certificateKey: key}
	if err := c.Init(certificateRuntime{m.rt, settings}); err != nil {
		return nil, err
	}
	c.persistCertificate = func(s map[string]interface{}) error { return p.SaveCertificateWSS(key, s) }
	m.certificates.items[key] = &certificateConnection{client: c}
	return c, nil
}
func (m *Module) certificateSnapshot() map[string]*certificateConnection {
	m.certificates.Lock()
	defer m.certificates.Unlock()
	out := map[string]*certificateConnection{}
	for k, c := range m.certificates.items {
		out[k] = c
	}
	return out
}
func (m *Module) stopCertificate(c *certificateConnection) {
	m.certificates.Lock()
	cancel, done := c.cancel, c.done
	c.cancel = nil
	m.certificates.Unlock()
	// Commands may themselves inspect WSS settings. Never join a worker holding the registry lock.
	if cancel != nil {
		cancel()
		<-done
	}
}
func (m *Module) runCertificates(ctx context.Context, p CertificateProvider) error {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	defer func() {
		for _, c := range m.certificateSnapshot() {
			m.stopCertificate(c)
		}
	}()
	for {
		profiles, present := p.CertificateProfiles(), p.CertificatePresence()
		for key := range profiles {
			_, _ = m.CertificateClient(key)
		}
		for key, c := range m.certificateSnapshot() {
			_, exists := profiles[key]
			if !exists || !present[key] {
				m.stopCertificate(c)
				c.client.mu.Lock()
				c.client.phase = "token_absent"
				c.client.mu.Unlock()
				continue
			}
			m.certificates.Lock()
			if c.cancel == nil {
				c.client.mu.Lock()
				c.client.nextRetry = time.Time{}
				c.client.mu.Unlock()
				childCtx, cancel := context.WithCancel(ctx)
				c.cancel = cancel
				c.done = make(chan struct{})
				done := c.done
				go func() { defer close(done); _ = c.client.Start(childCtx) }()
			}
			m.certificates.Unlock()
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}
func certificateContext(ctx context.Context, key string) context.Context {
	if key == "" {
		return ctx
	}
	return apibridge.WithCertificate(ctx, key)
}

// ValidateCertificateSettings also serves the offline certificate CLI.
func ValidateCertificateSettings(s map[string]interface{}) error {
	if id := asString(s["client_id"]); !clientIDPattern.MatchString(id) {
		return errors.New("Parafă / Client ID WSS invalid")
	}
	if secret := asString(s["device_secret"]); secret != "" && len(secret) < 32 {
		return errors.New("WSS device key must contain at least 32 bytes")
	}
	if raw := asString(s["url"]); raw != "" {
		u, e := url.Parse(raw)
		if e != nil || u.Scheme != "wss" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return errors.New("WSS URL must be wss:// without credentials, query or fragment")
		}
	}
	mode := firstNonEmpty(asString(s["auth_mode"]), "device_key")
	if mode != "device_key" && mode != "token_file" && mode != "token_endpoint" {
		return errors.New("invalid WSS auth_mode")
	}
	return nil
}
