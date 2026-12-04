package localhttp

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSIUISessionSigningUsesPrivateRuntimeKey(t *testing.T) {
	for _, protocol := range []string{"ecard", "siui", "siui-history", "siui-data", "html-print-formatter"} {
		t.Run(protocol, func(t *testing.T) {
			rt := &wssSecretRuntime{services: map[string]interface{}{"analyzer-config": map[string]interface{}{"protocol": protocol}}}
			first := &Module{rt: rt, utilitySessionKey: bytes.Repeat([]byte{1}, 32)}
			second := &Module{rt: rt, utilitySessionKey: bytes.Repeat([]byte{2}, 32)}
			claims := session{ID: "random-id", Username: "admin", UserType: 0, ExpiresAt: time.Now().Add(time.Minute)}
			token, err := first.encodeSessionToken(claims)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := first.decodeSessionToken(token); !ok {
				t.Fatal("own session rejected")
			}
			if _, ok := second.decodeSessionToken(token); ok {
				t.Fatal("session survived key rotation")
			}
			legacyRT := &wssSecretRuntime{services: map[string]interface{}{}}
			legacy := &Module{rt: legacyRT}
			forged, err := legacy.encodeSessionToken(claims)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := first.decodeSessionToken(forged); ok {
				t.Fatal("predictable legacy signing key accepted for SIUI")
			}
		})
	}
}

func TestHistoryUsesEquipmentSetup(t *testing.T) {
	rt := &wssSecretRuntime{services: map[string]interface{}{"analyzer-config": map[string]interface{}{"protocol": "siui-history"}}}
	m := &Module{rt: rt}
	if m.loginOnlyUtility() {
		t.Fatal("History must expose equipment setup for WSM credentials")
	}
}

func TestSIUISuperadminRequiresLocalMinusOneSession(t *testing.T) {
	rt := &wssSecretRuntime{services: map[string]interface{}{"analyzer-config": map[string]interface{}{"protocol": "siui-data"}}}
	m := &Module{rt: rt, utilitySessionKey: bytes.Repeat([]byte{9}, 32)}
	for _, userType := range []int{-1, 0, 1, -2} {
		token, e := m.encodeSessionToken(session{ID: "id", Username: "test", UserType: userType, ExpiresAt: time.Now().Add(time.Minute)})
		if e != nil {
			t.Fatal(e)
		}
		r := httptest.NewRequest("DELETE", "/api/siui-data/imports/test", nil)
		r.AddCookie(&http.Cookie{Name: m.sessionCookieName(), Value: token})
		if got := m.SessionSuperadmin(r); got != (userType == -1) {
			t.Fatalf("type %d: %v", userType, got)
		}
		r.Header.Set("Authorization", "Bearer irrelevant")
		if m.SessionSuperadmin(r) {
			t.Fatal("bearer request accepted as local superadmin")
		}
	}
}
