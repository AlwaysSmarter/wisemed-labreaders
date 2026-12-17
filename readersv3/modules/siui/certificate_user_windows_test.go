//go:build windows

package siui

import (
	"errors"
	"sync"
	"testing"

	"golang.org/x/sys/windows"
)

func TestCertificateUserImpersonation(t *testing.T) {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY|windows.TOKEN_DUPLICATE|windows.TOKEN_IMPERSONATE, &token); err != nil {
		t.Fatal(err)
	}
	defer token.Close()
	sentinel := errors.New("operation failure")
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := withCertificateUser(token, func() error {
				var threadToken windows.Token
				if err := windows.OpenThreadToken(windows.CurrentThread(), windows.TOKEN_QUERY, true, &threadToken); err != nil {
					return err
				}
				defer threadToken.Close()
				return sentinel
			})
			if !errors.Is(err, sentinel) {
				t.Errorf("impersonation/callback failed: %v", err)
			}
		}()
	}
	wg.Wait()
}

func TestCertificateUserMachineStore(t *testing.T) {
	token, err := certificateUserToken("LocalMachine")
	if token != 0 || err != nil {
		t.Fatalf("machine store changed identity: %v %v", token, err)
	}
	if _, err := certificateUserToken("invalid"); err == nil {
		t.Fatal("invalid store accepted")
	}
}

func TestImpersonatedCertificateStoreMatchesInteractiveStore(t *testing.T) {
	if certificateRegistryCacheErr != nil {
		t.Fatal(certificateRegistryCacheErr)
	}
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY|windows.TOKEN_DUPLICATE|windows.TOKEN_IMPERSONATE, &token); err != nil {
		t.Fatal(err)
	}
	defer token.Close()
	direct, err := listWindowsCertificates("CurrentUser", false)
	if err != nil {
		t.Fatal(err)
	}
	var impersonated []Certificate
	err = withCertificateUser(token, func() error {
		var err error
		impersonated, err = listWindowsCertificates("CurrentUser", false)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	want := make(map[string]bool)
	for _, c := range direct {
		want[c.Thumbprint] = true
	}
	for _, c := range impersonated {
		if !want[c.Thumbprint] {
			t.Fatalf("unexpected certificate under impersonation: %s", c.Thumbprint)
		}
		delete(want, c.Thumbprint)
	}
	if len(want) != 0 {
		t.Fatalf("impersonation lost %d certificates", len(want))
	}
}
