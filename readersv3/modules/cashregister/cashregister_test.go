package cashregister

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func testDevice() Device {
	return Device{ID: "front", Name: "Recepție", Type: "datecs-ro", Port: "COM3", BaudRate: 9600, DataBits: 8, Parity: "none", StopBits: "1", Encoding: "windows-1250", TimeoutMS: 500, VATGroup: 5, Operator: 1, Password: "0001", POS: 1, Enabled: true}
}
func testReceipt() Receipt {
	return Receipt{OperationID: "receipt1", DeviceID: "front", Items: []Item{{Name: "Serviciu", UnitPrice: "12.34", Quantity: "2.000", Unit: "buc"}}, Payment: "card"}
}
func reply(seq byte, cmd int, data string, status byte) []byte {
	body := []byte(data)
	b := []byte{1}
	b = append(b, nibble(len(body)+51)...)
	b = append(b, seq)
	b = append(b, nibble(cmd)...)
	b = append(b, body...)
	b = append(b, 4, 128, 128, status|128, 128, 128, 128, 128, 128, 5)
	b = append(b, nibble(checksum(b[1:]))...)
	b = append(b, 3)
	return b
}

type emulator struct {
	pluPrice       string
	mu             sync.Mutex
	state          FiscalState
	data           []byte
	calls          map[int]int
	fail           int
	executeFailure bool
	serial         string
	readError      bool
	opens          int
}

func (e *emulator) open(d Device) (*client, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.opens++
	e.data = nil
	e.readError = false
	return &client{port: e, seq: 32, timeout: time.Second, encoding: d.Encoding}, nil
}
func (e *emulator) SetReadTimeout(time.Duration) error { return nil }
func (e *emulator) Close() error                       { return nil }
func (e *emulator) Write(b []byte) (int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	cmd, _ := number(b[6:10])
	e.calls[cmd]++
	payload := string(b[10 : len(b)-6])
	failure := e.fail == cmd
	data := "0\t"
	if !failure || e.executeFailure {
		switch cmd {
		case 90:
			data = "0\tFP-700 RO\t1.0\tdate\ttime\tcrc\tsw\t" + e.serial + "\t"
		case 50:
			data = "0\t1\t21.00\t11.00\t0.00\t100.00\t0.00\t0.00\t0.00\tdate\t"
		case 76:
			s := e.state
			open := 0
			if s.Open {
				open = 1
			}
			data = fmt.Sprintf("0\t%d\t%d\t%d\t%d\t%d\t%s\t%s\t", open, s.Number, s.Z, s.FiscalNumber, s.Items, s.Amount, s.Paid)
		case 48:
			e.state = FiscalState{Open: true, Number: e.state.Number + 1, Z: 1, FiscalNumber: e.state.FiscalNumber + 1, Amount: "0.00", Paid: "0.00"}
		case 107:
			price := e.pluPrice
			if price == "" {
				price = "12.34"
			}
			data = "0\t1\t5\t1\t1\t0\t" + price + "\t0.00\t0.000\t1.000\t\t\t\t\tServiciu\t0\t"
		case 58:
			parts := strings.Split(payload, "\t")
			if parts[2] != "" {
				panic("PLU sale must use price from register")
			}
			value := e.pluPrice
			if value == "" {
				value = "12.34"
			}
			price, _ := scaled(value, 2, 999999999)
			quantity, _ := scaled(parts[1], 3, 99999999)
			previous, _ := money(e.state.Amount)
			e.state.Amount = amount(previous + (price*quantity+500)/1000)
			e.state.Items++
		case 49:
			p := strings.Split(payload, "\t")
			price, _ := scaled(p[2], 2, 999999999)
			quantity, _ := scaled(p[3], 3, 999999999)
			previous, _ := money(e.state.Amount)
			e.state.Amount = amount(previous + (price*quantity+500)/1000)
			e.state.Items++
		case 53:
			e.state.Paid = e.state.Amount
		case 56:
			e.state.Open = false
		case 60:
			e.state.Open = false
			e.state.Amount = "0.00"
		}
	}
	if failure {
		e.fail = 0
		e.readError = true
		return len(b), nil
	}
	status := byte(0)
	if e.state.Open {
		status = 8
	}
	e.data = reply(b[5], cmd, data, status)
	return len(b), nil
}
func (e *emulator) Read(b []byte) (int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.readError {
		e.readError = false
		return 0, io.ErrUnexpectedEOF
	}
	n := copy(b, e.data)
	e.data = e.data[n:]
	return n, nil
}
func newEmulator() *emulator {
	return &emulator{calls: map[int]int{}, serial: "DT0001", state: FiscalState{Number: 40, Z: 1, FiscalNumber: 20, Amount: "0.00", Paid: "0.00"}}
}
func newTestEngine(t *testing.T) (*Engine, *emulator, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cash.db")
	e, err := Open(path, []Device{testDevice()})
	if err != nil {
		t.Fatal(err)
	}
	sim := newEmulator()
	e.open = sim.open
	t.Cleanup(e.Close)
	return e, sim, path
}
func TestFrameValidation(t *testing.T) {
	b := reply(32, 90, "0\tFP700\t", 0)
	if _, err := parseFrame(b, 32, 90); err != nil {
		t.Fatal(err)
	}
	for _, offset := range []int{1, 5, 6, 10, len(b) - 3} {
		copyB := append([]byte(nil), b...)
		copyB[offset] ^= 1
		if _, err := parseFrame(copyB, 32, 90); err == nil {
			t.Fatalf("accepted corruption at %d", offset)
		}
	}
	for n := 0; n < 25; n++ {
		if _, err := parseFrame(b[:min(n, len(b))], 32, 90); err == nil {
			t.Fatal("accepted truncation")
		}
	}
}
func TestReceiptAmountAndInjection(t *testing.T) {
	r := testReceipt()
	cmds, err := receiptCommands(testDevice(), r)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(cmds[1].data, "12.34\t2.000") || cmds[2].data != "1\t24.68\t" {
		t.Fatal(cmds)
	}
	r.Items[0].Name = "item\t0"
	if _, err = receiptCommands(testDevice(), r); err == nil {
		t.Fatal("TAB injection")
	}
	r = testReceipt()
	r.Items[0].UnitPrice = "NaN"
	if _, err = receiptCommands(testDevice(), r); err == nil {
		t.Fatal("invalid money")
	}
}
func TestPrintDedupAndDeviceNumbers(t *testing.T) {
	e, sim, _ := newTestEngine(t)
	r := testReceipt()
	o, err := e.Print(context.Background(), "owner", r)
	if err != nil || o.State != "completed" || o.Fiscal == nil || o.Fiscal.Number != 41 {
		t.Fatalf("%+v %v", o, err)
	}
	for i := 0; i < 3; i++ {
		if _, err = e.Print(context.Background(), "owner", r); err != nil {
			t.Fatal(err)
		}
	}
	if sim.calls[48] != 1 || sim.calls[49] != 1 {
		t.Fatal("duplicate receipt", sim.calls)
	}
	r.Items[0].UnitPrice = "2.00"
	if _, err = e.Print(context.Background(), "owner", r); err == nil {
		t.Fatal("accepted changed operation")
	}
}
func TestRecoveryAcrossRestart(t *testing.T) {
	for _, cmd := range []int{49, 53, 56} {
		for _, executed := range []bool{false, true} {
			t.Run(fmt.Sprintf("cmd%d_executed%t", cmd, executed), func(t *testing.T) {
				e, sim, path := newTestEngine(t)
				sim.fail = cmd
				sim.executeFailure = executed
				o, err := e.Print(context.Background(), "owner", testReceipt())
				if err != nil || o.State != "unknown" {
					t.Fatalf("%+v %v", o, err)
				}
				e.Close()
				e, err = Open(path, []Device{testDevice()})
				if err != nil {
					t.Fatal(err)
				}
				defer e.Close()
				e.open = sim.open
				if _, err = e.BeginAction("owner", o.ID, "recover"); err != nil {
					t.Fatal(err)
				}
				o, err = e.Recover(context.Background(), "owner", o.ID)
				if err != nil || o.State != "completed" {
					t.Fatalf("%+v %v", o, err)
				}
				if sim.calls[48] != 1 || sim.state.Items != 1 || sim.state.Amount != "24.68" || sim.state.Paid != "24.68" {
					t.Fatalf("duplicate or wrong receipt %+v %v", sim.state, sim.calls)
				}
			})
		}
	}
}
func TestCancellation(t *testing.T) {
	e, sim, _ := newTestEngine(t)
	sim.fail = 49
	o, err := e.Print(context.Background(), "owner", testReceipt())
	if err != nil || o.State != "unknown" {
		t.Fatal(o, err)
	}
	if _, err = e.BeginAction("owner", o.ID, "cancel"); err != nil {
		t.Fatal(err)
	}
	o, err = e.Cancel(context.Background(), "owner", o.ID)
	if err != nil || o.State != "cancelled" || sim.calls[60] != 1 {
		t.Fatal(o, err, sim.calls)
	}
	if _, err = e.BeginAction("owner", o.ID, "cancel"); err != nil {
		t.Fatal(err)
	}
	if sim.calls[60] != 1 {
		t.Fatal("duplicate cancel")
	}
}
func TestCancelPaidAndForeignReceiptRefused(t *testing.T) {
	e, sim, _ := newTestEngine(t)
	sim.fail = 56
	o, _ := e.Print(context.Background(), "owner", testReceipt())
	e.BeginAction("owner", o.ID, "cancel")
	if _, err := e.Cancel(context.Background(), "owner", o.ID); err == nil {
		t.Fatal("paid cancellation")
	}
	if sim.calls[60] != 0 {
		t.Fatal("cancel was sent")
	}
}
func TestWrongDeviceAndAmbiguousCommentRecovery(t *testing.T) {
	e, sim, _ := newTestEngine(t)
	r := testReceipt()
	r.Comments = []string{"Fișa 123"}
	sim.fail = 54
	o, _ := e.Print(context.Background(), "owner", r)
	if _, err := e.Recover(context.Background(), "owner", o.ID); err == nil {
		t.Fatal("ambiguous comment replayed")
	}
	sim.serial = "DIFFERENT"
	if _, err := e.Recover(context.Background(), "owner", o.ID); err == nil {
		t.Fatal("wrong serial accepted")
	}
	if sim.calls[54] != 1 {
		t.Fatal(sim.calls)
	}
}
func TestReservationAndNotSentRetry(t *testing.T) {
	e, sim, _ := newTestEngine(t)
	o, fresh, err := e.Reserve("owner", testReceipt())
	if err != nil || !fresh || o.State != "queued" {
		t.Fatal(o, fresh, err)
	}
	_, fresh, err = e.Reserve("owner", testReceipt())
	if fresh || err != nil {
		t.Fatal(fresh, err)
	}
	e.MarkNotSent("owner", o.ID, io.EOF)
	e.BeginAction("owner", o.ID, "recover")
	o, err = e.Recover(context.Background(), "owner", o.ID)
	if err != nil || o.State != "completed" || sim.calls[48] != 1 {
		t.Fatal(o, err)
	}
}
func TestConcurrentDuplicate(t *testing.T) {
	e, sim, _ := newTestEngine(t)
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := e.Print(context.Background(), "owner", testReceipt())
			if err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if sim.calls[48] != 1 {
		t.Fatal(sim.calls)
	}
}
func TestPendingConfigProtection(t *testing.T) {
	e, sim, _ := newTestEngine(t)
	sim.fail = 49
	e.Print(context.Background(), "owner", testReceipt())
	d := testDevice()
	d.Port = "COM4"
	called := false
	if err := e.Configure([]Device{d}, func() error { called = true; return nil }); err == nil || called {
		t.Fatal("modified pending device")
	}
}
func TestClosedReceiptCannotCancel(t *testing.T) {
	e, _, _ := newTestEngine(t)
	o, _ := e.Print(context.Background(), "owner", testReceipt())
	if _, err := e.BeginAction("owner", o.ID, "cancel"); err == nil {
		t.Fatal("closed receipt allowed cancellation")
	}
}
func FuzzParseFrame(f *testing.F) {
	f.Add(reply(32, 90, "0\t", 0))
	f.Fuzz(func(t *testing.T, b []byte) { _, _ = parseFrame(b, 32, 90) })
}

func TestDatabaseLockReportsCompetingInstanceAndReleases(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cash.db")
	first, err := Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Open(path, nil)
	if err == nil {
		second.Close()
		first.Close()
		t.Fatal("second instance acquired database")
	}
	if strings.Contains(err.Error(), "<nil>") || !strings.Contains(err.Error(), path) {
		t.Fatal(err)
	}
	first.Close()
	second, err = Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	second.Close()
}
