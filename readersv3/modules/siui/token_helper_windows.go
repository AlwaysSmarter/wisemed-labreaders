//go:build windows

package siui

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const tokenHelperFlag = "--wisemed-siui-token-helper"
const tokenHelperSecretEnv = "WISEMED_SIUI_HELPER_SECRET"

var inTokenHelper bool
var tokenHelperSlots = make(chan struct{}, 1)

// The same packaged executable implements the worker before application flags,
// configuration, services or HTTP listeners are initialized.
func init() {
	if len(os.Args) != 3 || os.Args[1] != tokenHelperFlag {
		return
	}
	inTokenHelper = true
	os.Exit(serveTokenHelper(os.Args[2]))
}

func serveTokenHelper(address string) int {
	host, _, err := net.SplitHostPort(address)
	if err != nil || host != "127.0.0.1" {
		return 2
	}
	secret := os.Getenv(tokenHelperSecretEnv)
	os.Unsetenv(tokenHelperSecretEnv)
	if len(secret) != 64 {
		return 2
	}
	// A hard watchdog also bounds native calls which ignore Go cancellation.
	watchdog := time.AfterFunc(125*time.Second, func() { os.Exit(3) })
	defer watchdog.Stop()
	conn, err := net.DialTimeout("tcp4", address, 5*time.Second)
	if err != nil {
		return 2
	}
	defer conn.Close()
	if _, err = io.WriteString(conn, secret); err != nil {
		return 2
	}
	var request tokenHelperRequest
	if err = readTokenHelperMessage(conn, &request); err != nil {
		return 2
	}
	defer clear(request.PIN)
	// The parent owns this socket. If it stops or crashes, exit even while the
	// token provider is blocked. No persistent user task or service is installed.
	go func() { _, _ = io.Copy(io.Discard, conn); os.Exit(3) }()
	response := executeTokenHelper(request)
	if err := writeTokenHelperMessage(conn, response); err != nil {
		return 2
	}
	return 0
}

func executeTokenHelper(request tokenHelperRequest) (response tokenHelperResponse) {
	cfg := request.Config
	if cfg.Store != "CurrentUser" && cfg.Store != "LocalMachine" {
		response.Error = "invalid certificate store"
		return
	}
	if request.Operation != "enumerate" && request.Operation != "ping" {
		if len(request.PIN) == 0 {
			response.Error = errServiceTokenPINRequired.Error()
			return
		}
		rejected := false
		cfg.pin = &pinVault{isolatedBegin: func() ([]byte, func(pinOutcome), error) {
			if rejected {
				return nil, func(pinOutcome) {}, errors.New("PIN rejected; automatic retry forbidden")
			}
			return request.PIN, func(outcome pinOutcome) {
				if outcome == pinRejected {
					rejected = true
					response.Outcome = pinRejected
				} else if outcome == pinSuccess && !rejected {
					response.Outcome = pinSuccess
				}
			}, nil
		}}
	}
	backend := nativeBackend{cfg: cfg}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	var err error
	switch request.Operation {
	case "ping":
	case "enumerate":
		response.Certificates, err = enumerateWindowsCertificatesNative(cfg.Store, request.ProbeKey)
		if err == nil && len(response.Certificates) == 0 && cfg.Store == "CurrentUser" {
			token, e := windows.OpenCurrentProcessToken()
			if e == nil {
				user, e := token.GetTokenUser()
				token.Close()
				if e == nil {
					err = fmt.Errorf("CurrentUser: niciun certificat pentru utilizatorul procesului auxiliar (SID %s). Verificati daca este acelasi utilizator ca la rularea din consola", user.User.Sid.String())
				}
			}
		}
	case "http":
		response.Status, response.Headers, response.Data, err = backend.Do(ctx, request.Method, request.URL, request.Headers, request.Data)
	case "sign":
		response.Data, err = backend.SignInvoice(ctx, request.Data)
	default:
		err = errors.New("unknown token helper operation")
	}
	if err != nil {
		response.BeforeSend = connectionFailedBeforeSend(err)
		response.TimedOut = errors.Is(err, context.DeadlineExceeded)
		response.Error = err.Error()
	}
	return
}

func (n nativeBackend) tokenOperation(parent context.Context, request tokenHelperRequest) (response tokenHelperResponse, err error) {
	ctx, cancel := context.WithTimeout(parent, 120*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return response, err
	}
	select {
	case tokenHelperSlots <- struct{}{}:
		defer func() { <-tokenHelperSlots }()
	case <-ctx.Done():
		return response, ctx.Err()
	}
	request.Config = n.cfg
	request.Config.Profiles = nil // Never disclose unrelated profiles to the worker.
	if request.Operation != "enumerate" && request.Operation != "ping" {
		if !n.cfg.pin.available(n.cfg) {
			return response, errServiceTokenPINRequired
		}
		pin, finish, e := n.cfg.pin.begin(n.cfg)
		if e != nil {
			return response, e
		}
		defer func() { finish(response.Outcome); clear(pin) }()
		if len(pin) == 0 {
			return response, errServiceTokenPINRequired
		}
		request.PIN = pin
	}
	token, err := helperUserToken(ctx, n.cfg.Store)
	if err != nil {
		return response, err
	}
	if token != 0 {
		defer token.Close()
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return response, err
	}
	defer listener.Close()
	stopListener := context.AfterFunc(ctx, func() { listener.Close() })
	defer stopListener()
	secretBytes := make([]byte, 32)
	if _, err = rand.Read(secretBytes); err != nil {
		return response, err
	}
	secret := hex.EncodeToString(secretBytes)
	clear(secretBytes)
	executable, err := os.Executable()
	if err != nil {
		return response, err
	}
	cmd := exec.CommandContext(ctx, executable, tokenHelperFlag, listener.Addr().String())
	cmd.Dir = filepath.Dir(executable)
	cmd.SysProcAttr = &syscall.SysProcAttr{Token: syscall.Token(token), HideWindow: true, CreationFlags: 0x08000000, NoInheritHandles: true}
	environment := os.Environ()
	if token != 0 {
		environment, err = token.Environ(false)
		if err != nil {
			return response, err
		}
	}
	for _, item := range environment {
		if !strings.HasPrefix(strings.ToUpper(item), tokenHelperSecretEnv+"=") {
			cmd.Env = append(cmd.Env, item)
		}
	}
	cmd.Env = append(cmd.Env, tokenHelperSecretEnv+"="+secret)
	// No PIN, credentials or payload in arguments, environment, disk or logs.
	if err = cmd.Start(); err != nil {
		return response, fmt.Errorf("start token helper: %w", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait(); listener.Close() }()
	defer func() { _ = cmd.Process.Kill(); <-done }()
	var conn net.Conn
	for {
		conn, err = listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return response, fmt.Errorf("token helper timed out or cancelled: %w", ctx.Err())
			}
			return response, errors.New("token helper exited before connecting")
		}
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		presented := make([]byte, 64)
		_, e := io.ReadFull(conn, presented)
		if e == nil && subtle.ConstantTimeCompare(presented, []byte(secret)) == 1 {
			break
		}
		conn.Close()
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	stopConn := context.AfterFunc(ctx, func() { conn.Close() })
	defer stopConn()
	if err = writeTokenHelperMessage(conn, request); err == nil {
		err = readTokenHelperMessage(conn, &response)
	}
	if err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return response, fmt.Errorf("token helper did not complete; operation was not retried: %w", err)
	}
	if response.Error != "" {
		err = errors.New(response.Error)
		if response.TimedOut {
			err = fmt.Errorf("%s: %w", response.Error, context.DeadlineExceeded)
		}
		if response.BeforeSend {
			err = &net.OpError{Op: "dial", Net: "tcp", Err: err}
		}
		return response, err
	}
	return response, nil
}

var helperUserTokenSlot = make(chan struct{}, 1)

// WTS itself is an external Windows service. Bound that lookup too and close a
// token which arrives after cancellation; do not pile up abandoned WTS calls.
func helperUserToken(ctx context.Context, store string) (windows.Token, error) {
	select {
	case helperUserTokenSlot <- struct{}{}:
	default:
		return 0, errors.New("Windows user-session lookup is still busy")
	}
	type result struct {
		token windows.Token
		err   error
	}
	done := make(chan result)
	go func() {
		token, err := certificateUserToken(store)
		<-helperUserTokenSlot
		select {
		case done <- result{token, err}:
		case <-ctx.Done():
			if token != 0 {
				token.Close()
			}
		}
	}()
	select {
	case r := <-done:
		return r.token, r.err
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}
