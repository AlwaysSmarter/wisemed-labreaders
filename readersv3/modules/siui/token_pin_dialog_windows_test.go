//go:build windows

package siui

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

func TestServiceRequiresPINForTLSAndCMS(t *testing.T) {
	old := tokenProcessSessionID
	t.Cleanup(func() { tokenProcessSessionID = old })
	tokenProcessSessionID = func() (uint32, error) { return 0, nil }
	for _, store := range []string{"CurrentUser", "LocalMachine"} {
		for _, state := range []string{"missing", "blocked", "expired", "unreadable"} {
			t.Run(store+"/"+state, func(t *testing.T) {
				v, cfg := testPIN(t)
				cfg.Store = store
				switch state {
				case "missing":
					cfg.pin = nil
				case "blocked":
					if err := v.write(map[string]pinRecord{pinIdentity(cfg): {Sealed: []byte("test"), Blocked: true}}); err != nil {
						t.Fatal(err)
					}
				case "expired":
					v.manual = map[string][]byte{pinIdentity(cfg): []byte("test")}
					v.until = time.Now().Add(-time.Minute)
				case "unreadable":
					if err := os.WriteFile(v.path, []byte("invalid JSON"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				n := nativeBackend{cfg: cfg}
				// Invalid URL/certificate ensures the guard precedes network, hardware,
				// user-session enumeration and PowerShell, without real SIUI traffic.
				_, _, _, err := n.Do(context.Background(), "POST", "invalid", nil, nil)
				if !errors.Is(err, errServiceTokenPINRequired) {
					t.Fatalf("TLS: %v", err)
				}
				_, err = n.SignInvoice(context.Background(), []byte("test"))
				if !errors.Is(err, errServiceTokenPINRequired) {
					t.Fatalf("CMS: %v", err)
				}
			})
		}
	}
}

func TestInteractivePINAllowsDriverFallback(t *testing.T) {
	old := tokenProcessSessionID
	t.Cleanup(func() { tokenProcessSessionID = old })
	for _, session := range []uint32{1, 7} {
		tokenProcessSessionID = func() (uint32, error) { return session, nil }
		for _, store := range []string{"CurrentUser", "LocalMachine"} {
			n := nativeBackend{cfg: settings{Store: store}}
			_, release, active, err := n.pinCertificate()
			release()
			if active || err != nil {
				t.Fatalf("session %d store %s: active=%v err=%v", session, store, active, err)
			}
		}
	}
}

func TestPINSessionDetectionFailureDoesNotOpenDialog(t *testing.T) {
	old := tokenProcessSessionID
	t.Cleanup(func() { tokenProcessSessionID = old })
	sentinel := errors.New("session query failed")
	tokenProcessSessionID = func() (uint32, error) { return 0, sentinel }
	n := nativeBackend{cfg: settings{Store: "LocalMachine"}}
	_, release, active, err := n.pinCertificate()
	release()
	if !active || !errors.Is(err, sentinel) {
		t.Fatalf("active=%v err=%v", active, err)
	}
}

func TestAvailableBridgePINDoesNotUseDriverDialog(t *testing.T) {
	old := tokenProcessSessionID
	t.Cleanup(func() { tokenProcessSessionID = old })
	tokenProcessSessionID = func() (uint32, error) {
		t.Error("available bridge PIN must not enter driver-dialog fallback")
		return 0, nil
	}
	for _, state := range []string{"saved", "temporary"} {
		t.Run(state, func(t *testing.T) {
			v, cfg := testPIN(t)
			cfg.Store = "LocalMachine"
			if state == "saved" {
				if err := v.write(map[string]pinRecord{pinIdentity(cfg): {Sealed: []byte("test")}}); err != nil {
					t.Fatal(err)
				}
			} else {
				v.manual = map[string][]byte{pinIdentity(cfg): []byte("test")}
				v.until = time.Now().Add(time.Minute)
			}
			n := nativeBackend{cfg: cfg}
			_, release, active, err := n.pinCertificate()
			release()
			// The deliberately invalid thumbprint stops before hardware access.
			if !active || err == nil || errors.Is(err, errServiceTokenPINRequired) {
				t.Fatalf("PIN path not selected: active=%v err=%v", active, err)
			}
		})
	}
}
