//go:build windows

package siui

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestTokenHelperRoundTripWithoutHardware(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	n := nativeBackend{cfg: settings{Store: "LocalMachine"}}
	for i := 0; i < 2; i++ {
		result, err := n.tokenOperation(ctx, tokenHelperRequest{Operation: "ping"})
		if err != nil || result.Error != "" {
			t.Fatalf("helper round trip %d: %+v %v", i, result, err)
		}
	}
}

func TestTokenHelperExitsWhenParentDisconnects(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	_ = listener.(*net.TCPListener).SetDeadline(time.Now().Add(10 * time.Second))
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, tokenHelperFlag, listener.Addr().String())
	secret := strings.Repeat("a", 64)
	cmd.Env = append(os.Environ(), tokenHelperSecretEnv+"="+secret)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	conn, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	auth := make([]byte, 64)
	if _, err := io.ReadFull(conn, auth); err != nil || string(auth) != secret {
		conn.Close()
		t.Fatalf("authentication: %v", err)
	}
	conn.Close()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("orphan helper survived lost parent")
	}
}

func TestTokenHelperCancellationAndNoPIN(t *testing.T) {
	n := nativeBackend{cfg: settings{Store: "LocalMachine"}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := n.tokenOperation(ctx, tokenHelperRequest{Operation: "ping"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	_, err = n.tokenOperation(context.Background(), tokenHelperRequest{Operation: "sign"})
	if !errors.Is(err, errServiceTokenPINRequired) {
		t.Fatalf("missing PIN launched driver: %v", err)
	}
}
