//go:build windows

package siui

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Crypto providers may open HKCU themselves. Disable predefined-handle caching
// before runtime initialization so impersonated operations cannot reuse the
// service account's registry view. See RegDisablePredefinedCacheEx on MS Learn.
var certificateRegistryCacheErr = initializeCertificateRegistry()

func initializeCertificateRegistry() error {
	// The service no longer loads certificate providers. Avoid changing its
	// process-wide registry behavior; only an isolated worker may need this.
	if len(os.Args) < 2 || os.Args[1] != tokenHelperFlag {
		return nil
	}
	var session uint32
	if err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &session); err != nil {
		return err
	}
	if session != 0 {
		return nil
	}
	status, _, _ := windows.NewLazySystemDLL("advapi32.dll").NewProc("RegDisablePredefinedCacheEx").Call()
	if status != 0 {
		return fmt.Errorf("disable service registry cache: %w", syscall.Errno(status))
	}
	return nil
}

// A service's CurrentUser is LocalSystem, not the person using the token.
// Resolve anew for each operation so logon/logoff never leaves a cached identity.
// Ambiguous multi-user hosts must use an explicitly configured machine store.
func certificateUserToken(store string) (windows.Token, error) {
	if store != "CurrentUser" && store != "LocalMachine" {
		return 0, errors.New("invalid certificate store")
	}
	if store == "LocalMachine" {
		return 0, nil
	}
	var processSession uint32
	if err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &processSession); err != nil {
		return 0, err
	}
	if processSession != 0 {
		return 0, nil
	}
	var sessions *windows.WTS_SESSION_INFO
	var count uint32
	if err := windows.WTSEnumerateSessions(0, 0, 1, &sessions, &count); err != nil {
		return 0, fmt.Errorf("enumerate Windows user sessions: %w", err)
	}
	defer windows.WTSFreeMemory(uintptr(unsafe.Pointer(sessions)))
	var active []uint32
	for _, session := range unsafe.Slice(sessions, count) {
		if session.SessionID != 0 && session.State == windows.WTSActive {
			active = append(active, session.SessionID)
		}
	}
	session, err := singleCertificateSession(active)
	if err != nil {
		return 0, err
	}
	var token windows.Token
	if err = windows.WTSQueryUserToken(session, &token); err != nil {
		return 0, fmt.Errorf("access Windows user certificate store: service must run as LocalSystem with SeTcbPrivilege: %w", err)
	}
	return token, nil
}

var impersonateCertificateUser = windows.NewLazySystemDLL("advapi32.dll").NewProc("ImpersonateLoggedOnUser")

// Use a dedicated locked thread: TLS can invoke crypto.Signer on another
// goroutine. Never return an impersonated thread to Go's scheduler, even if
// reverting the identity fails. Token ownership remains with the caller.
func withCertificateUser(token windows.Token, operation func() error) error {
	if token == 0 {
		return operation()
	}
	if certificateRegistryCacheErr != nil {
		return certificateRegistryCacheErr
	}
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		ok, _, err := impersonateCertificateUser.Call(uintptr(token))
		if ok == 0 {
			runtime.UnlockOSThread()
			done <- fmt.Errorf("impersonate certificate user: %w", err)
			return
		}
		var operationErr error
		defer func() {
			err := windows.RevertToSelf()
			if err == nil {
				runtime.UnlockOSThread()
			} else {
				operationErr = errors.Join(operationErr, fmt.Errorf("revert certificate user: %w", err))
			}
			// On failure the goroutine exits locked, causing Go to destroy the thread.
			done <- operationErr
		}()
		operationErr = operation()
	}()
	return <-done
}

// Use the same logical CurrentUser store as an interactive process, including
// registered physical providers. HKCU caching is disabled for service processes.
// Verify the impersonated profile is loaded: never silently use .DEFAULT.
func openWindowsCertificateStore(location string) (windows.Handle, error) {
	flags := uint32(windows.CERT_STORE_OPEN_EXISTING_FLAG | windows.CERT_STORE_READONLY_FLAG)
	name := "MY"
	switch location {
	case "LocalMachine":
		flags |= windows.CERT_SYSTEM_STORE_LOCAL_MACHINE
	case "CurrentUser":
		flags |= windows.CERT_SYSTEM_STORE_CURRENT_USER
		var threadToken windows.Token
		err := windows.OpenThreadToken(windows.CurrentThread(), windows.TOKEN_QUERY, true, &threadToken)
		if err == nil {
			defer threadToken.Close()
			user, err := threadToken.GetTokenUser()
			if err != nil {
				return 0, err
			}
			hive, err := registry.OpenKey(registry.USERS, user.User.Sid.String(), registry.QUERY_VALUE)
			if err != nil {
				return 0, fmt.Errorf("profilul Windows al utilizatorului %s nu este incarcat: %w", user.User.Sid.String(), err)
			}
			hive.Close()
		} else if !errors.Is(err, windows.ERROR_NO_TOKEN) {
			return 0, err
		}
	default:
		return 0, errors.New("invalid certificate store")
	}
	wideName := wide(name)
	store, err := windows.CertOpenStore(windows.CERT_STORE_PROV_SYSTEM_W, 0, 0, flags, uintptr(unsafe.Pointer(wideName)))
	runtime.KeepAlive(wideName)
	return store, err
}
