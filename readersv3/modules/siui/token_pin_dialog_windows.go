//go:build windows

package siui

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
)

var errServiceTokenPINRequired = errors.New("Accesul automat la token nu poate afișa fereastra driverului pentru PIN (serviciu Windows/proces auxiliar fără interfață). Furnizați PIN-ul tokenului prin bridge sau salvați-l criptat în Setări → CNAS pentru operațiuni automate. Dacă PIN-ul este blocat sau indisponibil, actualizați-l înainte de a reîncerca.")

var tokenProcessSessionID = func() (uint32, error) {
	var session uint32
	err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &session)
	return session, err
}

func requireInteractivePINDialog() error {
	session, err := tokenProcessSessionID()
	if err != nil {
		return fmt.Errorf("Nu se poate verifica sesiunea Windows pentru dialogul PIN: %w", err)
	}
	if session == 0 {
		return errServiceTokenPINRequired
	}
	return nil
}
