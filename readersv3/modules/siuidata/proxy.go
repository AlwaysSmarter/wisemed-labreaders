package siuidata

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// Only the immediate configured peer may attest to TLS terminated upstream.
// nginx must overwrite X-Forwarded-Proto, not append client-provided values.
func (m *Module) requestHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	proto := r.Header.Values("X-Forwarded-Proto")
	if len(proto) != 1 || !strings.EqualFold(strings.TrimSpace(proto[0]), "https") {
		return false
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	peer = peer.Unmap()
	m.cfgMu.RLock()
	defer m.cfgMu.RUnlock()
	for _, value := range m.cfg.TrustedProxies {
		if ip, err := netip.ParseAddr(value); err == nil && ip.Unmap() == peer {
			return true
		}
		if prefix, err := netip.ParsePrefix(value); err == nil && prefix.Contains(peer) {
			return true
		}
	}
	return false
}
