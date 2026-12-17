package siui

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestTokenHelperProtocolPreservesResults(t *testing.T) {
	want := tokenHelperResponse{Status: 200, Data: []byte("signed content"), Outcome: pinRejected, Error: "provider rejected PIN", BeforeSend: false}
	var wire bytes.Buffer
	if err := writeTokenHelperMessage(&wire, want); err != nil {
		t.Fatal(err)
	}
	var got tokenHelperResponse
	if err := readTokenHelperMessage(&wire, &got); err != nil {
		t.Fatal(err)
	}
	if got.Status != want.Status || got.Outcome != pinRejected || string(got.Data) != string(want.Data) || got.Error != want.Error {
		t.Fatal(got)
	}
	if err := readTokenHelperMessage(strings.NewReader(`{"Data":`), &got); err == nil {
		t.Fatal("truncated response accepted")
	}
}

func TestIsolatedPINLeaseDoesNotReadOrWriteVault(t *testing.T) {
	outcome := pinUnrelated
	secret := []byte("synthetic-PIN")
	v := &pinVault{path: "nonexistent-vault", isolatedBegin: func() ([]byte, func(pinOutcome), error) {
		return secret, func(o pinOutcome) { outcome = o }, nil
	}}
	if !v.available(settings{}) {
		t.Fatal("lease unavailable")
	}
	pin, finish, err := v.begin(settings{})
	if err != nil || string(pin) != string(secret) {
		t.Fatal(err)
	}
	finish(pinRejected)
	if outcome != pinRejected {
		t.Fatal("PIN rejection lost")
	}
	v.isolatedBegin = func() ([]byte, func(pinOutcome), error) { return nil, nil, errors.New("blocked") }
	if _, _, err := v.begin(settings{}); err == nil {
		t.Fatal("blocked lease accepted")
	}
}
