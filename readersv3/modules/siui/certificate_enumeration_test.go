package siui

import (
	"errors"
	"testing"
	"time"
)

func TestCertificateEnumerationTimeoutRetainsExclusiveSlot(t *testing.T) {
	gate := certificateEnumerationGate{busy: make(chan struct{}, 1)}
	release := make(chan struct{})
	defer close(release)
	started := make(chan struct{})
	_, err := gate.run(20*time.Millisecond, func() ([]Certificate, error) {
		close(started)
		<-release
		return nil, nil
	})
	if err == nil {
		t.Fatal("stalled native call did not time out")
	}
	<-started
	called := false
	if _, err := gate.run(time.Second, func() ([]Certificate, error) { called = true; return nil, nil }); err == nil || called {
		t.Fatal("timeout allowed a second native call while driver is still blocked")
	}
}

func TestCertificateEnumerationPropagatesResultAndReleasesSlot(t *testing.T) {
	gate := certificateEnumerationGate{busy: make(chan struct{}, 1)}
	sentinel := errors.New("provider failed")
	certs, err := gate.run(time.Second, func() ([]Certificate, error) { return []Certificate{{Thumbprint: "test"}}, sentinel })
	if !errors.Is(err, sentinel) || len(certs) != 1 {
		t.Fatalf("certificates=%v err=%v", certs, err)
	}
	deadline := time.Now().Add(time.Second)
	for len(gate.busy) != 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if _, err := gate.run(time.Second, func() ([]Certificate, error) { return nil, nil }); err != nil {
		t.Fatal(err)
	}
}
