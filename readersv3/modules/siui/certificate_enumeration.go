package siui

import (
	"errors"
	"time"
)

// Native certificate providers cannot reliably be cancelled. Keep at most one
// call in flight, even after its caller times out, rather than accumulating
// locked OS threads or invoking a stalled smart-card driver concurrently.
type certificateEnumerationGate struct{ busy chan struct{} }

func (g certificateEnumerationGate) run(timeout time.Duration, enumerate func() ([]Certificate, error)) ([]Certificate, error) {
	select {
	case g.busy <- struct{}{}:
	default:
		return nil, errors.New("Recitirea certificatelor este deja in curs in Windows. Driverul tokenului nu a raspuns inca; nu se porneste o recitire suplimentara")
	}
	type result struct {
		certificates []Certificate
		err          error
	}
	done := make(chan result, 1)
	go func() {
		certs, err := enumerate()
		<-g.busy
		done <- result{certs, err}
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case r := <-done:
		return r.certificates, r.err
	case <-timer.C:
		return nil, errors.New("Windows/driverul tokenului nu a raspuns la recitirea certificatelor in timpul permis. Aplicatia ramane disponibila; verificati tokenul si serviciul Smart Card")
	}
}
