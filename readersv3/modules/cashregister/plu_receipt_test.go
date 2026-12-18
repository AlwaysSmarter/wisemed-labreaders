package cashregister

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
)

func pluDevice() Device {
	d := testDevice()
	d.Mode = "cash-register"
	d.Model = "dp25-ro-2018"
	return d
}
func pluReceipt() Receipt { r := testReceipt(); r.Items = []Item{{PLU: "1"}}; return r }
func TestPLUReceiptAndRecovery(t *testing.T) {
	for _, code := range []int{0, 58, 53, 56} {
		for _, executed := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d_%t", code, executed), func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "cash.db")
				e, err := Open(path, []Device{pluDevice()})
				if err != nil {
					t.Fatal(err)
				}
				defer func() { e.Close() }()
				sim := newEmulator()
				e.open = sim.open
				sim.fail = code
				sim.executeFailure = executed
				if _, fresh, err := e.Reserve("owner", pluReceipt()); err != nil || !fresh {
					t.Fatal(fresh, err)
				}
				out, err := e.Print(context.Background(), "owner", pluReceipt())
				if err != nil {
					t.Fatal(err)
				}
				if code != 0 {
					if out.State != "unknown" {
						t.Fatal(out)
					}
					e.Close()
					e, err = Open(path, []Device{pluDevice()})
					if err != nil {
						t.Fatal(err)
					}
					e.open = sim.open
					if _, err = e.BeginAction("owner", out.ID, "recover"); err != nil {
						t.Fatal(err)
					}
					out, err = e.Recover(context.Background(), "owner", out.ID)
				}
				if err != nil || out.State != "completed" || sim.state.Amount != "12.34" || sim.state.Items != 1 || sim.calls[48] != 1 || sim.calls[49] != 0 {
					t.Fatal(out, err, sim.state, sim.calls)
				}
				before := sim.calls[58]
				if _, err = e.Print(context.Background(), "owner", pluReceipt()); err != nil || sim.calls[58] != before {
					t.Fatal("duplicate PLU sale", err)
				}
			})
		}
	}
}
func TestPLUPriceChangeStopsRecovery(t *testing.T) {
	e, err := Open(filepath.Join(t.TempDir(), "cash.db"), []Device{pluDevice()})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	sim := newEmulator()
	sim.fail = 58
	e.open = sim.open
	out, err := e.Print(context.Background(), "owner", pluReceipt())
	if err != nil || out.State != "unknown" {
		t.Fatal(out, err)
	}
	sim.pluPrice = "99.00"
	e.BeginAction("owner", out.ID, "recover")
	out, err = e.Recover(context.Background(), "owner", out.ID)
	if err != nil {
		t.Fatal(err)
	}
	if out.State != "unknown" || sim.calls[58] != 1 || sim.calls[53] != 0 {
		t.Fatal("changed price was sold", out, sim.calls)
	}
}
func TestPLUInputRejectsOverrides(t *testing.T) {
	r := pluReceipt()
	if err := validateReceiptInput(pluDevice(), r); err != nil {
		t.Fatal(err)
	}
	r.Items[0].UnitPrice = "0.01"
	if err := validateReceiptInput(pluDevice(), r); err == nil {
		t.Fatal("price override accepted")
	}
	r = pluReceipt()
	if err := validateReceiptInput(testDevice(), r); err == nil {
		t.Fatal("wrong mode accepted")
	}
	r.Items[0].Quantity = "100000.000"
	if err := validateReceiptInput(pluDevice(), r); err == nil {
		t.Fatal("invalid quantity accepted")
	}
}

func TestPLURetryBeforeOpening(t *testing.T) {
	e, err := Open(filepath.Join(t.TempDir(), "cash.db"), []Device{pluDevice()})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	sim := newEmulator()
	e.open = sim.open
	r := pluReceipt()
	if _, _, err = e.Reserve("owner", r); err != nil {
		t.Fatal(err)
	}
	e.MarkNotSent("owner", r.OperationID, fmt.Errorf("offline"))
	if _, err = e.BeginAction("owner", r.OperationID, "recover"); err != nil {
		t.Fatal(err)
	}
	out, err := e.Recover(context.Background(), "owner", r.OperationID)
	if err != nil || out.State != "completed" || sim.state.Amount != "12.34" {
		t.Fatal(out, err, sim.state)
	}
}
