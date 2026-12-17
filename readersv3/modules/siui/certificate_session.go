package siui

import "errors"

func singleCertificateSession(active []uint32) (uint32, error) {
	switch len(active) {
	case 0:
		return 0, errors.New("CurrentUser: nicio sesiune Windows activă; autentificați utilizatorul tokenului sau configurați LocalMachine")
	case 1:
		return active[0], nil
	default:
		return 0, errors.New("CurrentUser: mai multe sesiuni Windows active; utilizatorul tokenului este ambiguu; configurați LocalMachine sau rulați bridge-ul în sesiunea utilizatorului")
	}
}
