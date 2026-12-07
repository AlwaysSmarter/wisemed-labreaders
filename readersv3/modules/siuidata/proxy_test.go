package siuidata

import (
	"bytes"
	"crypto/tls"
	"github.com/golang-jwt/jwt/v5"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestTrustedProxyHTTPS(t *testing.T) {
	m := &Module{cfg: defaultSettings(), key: bytes.Repeat([]byte{7}, 32)}
	m.cfg.TrustedProxies = []string{"127.0.0.1", "::1", "10.20.0.0/24"}
	now := time.Now()
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"iss": "wisemed-siui-data", "aud": "siui-data-api", "sub": "wisemed", "iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix()}).SignedString(m.key)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, peer, proto string
		tls, ok           bool
	}{
		{"nginx", "127.0.0.1:1234", "https", false, true},
		{"ipv6", "[::1]:1234", "https", false, true},
		{"cidr", "10.20.0.5:1234", "https", false, true},
		{"spoof", "192.0.2.1:1234", "https", false, false},
		{"plain", "127.0.0.1:1234", "http", false, false},
		{"absent", "127.0.0.1:1234", "", false, false},
		{"chain", "127.0.0.1:1234", "https, http", false, false},
		{"direct", "192.0.2.1:1234", "", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "http://siui.example/api/siui-data/test", nil)
			r.RemoteAddr = tc.peer
			r.Header.Set("X-Forwarded-Proto", tc.proto)
			r.Header.Set("Origin", "https://siui.example")
			r.Header.Set("Authorization", "Bearer "+token)
			if tc.tls {
				r.TLS = &tls.ConnectionState{}
			}
			w := httptest.NewRecorder()
			m.authenticate(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })).ServeHTTP(w, r)
			if (w.Code == 204) != tc.ok {
				t.Fatalf("status %d: %s", w.Code, w.Body.String())
			}
		})
	}
	r := httptest.NewRequest("GET", "http://siui.example", nil)
	r.RemoteAddr = "127.0.0.1:1234"
	r.Header.Add("X-Forwarded-Proto", "https")
	r.Header.Add("X-Forwarded-Proto", "https")
	if m.requestHTTPS(r) {
		t.Fatal("duplicate headers accepted")
	}
	m.cfg.TrustedProxies = nil
	r.Header.Set("X-Forwarded-Proto", "https")
	if m.requestHTTPS(r) {
		t.Fatal("trust enabled by default")
	}
	c := defaultSettings()
	c.TrustedProxies = []string{"nginx.example"}
	if c.validate() == nil {
		t.Fatal("invalid proxy accepted")
	}
}
