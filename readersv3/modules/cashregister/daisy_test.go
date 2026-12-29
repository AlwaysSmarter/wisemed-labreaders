package cashregister

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func daisyDevice() Device {
	d := testDevice()
	d.Type = "daisy-ro"
	d.Model = "daisy-compact-m-ro"
	d.Department = 1
	return d
}
func daisyReply(seq byte, cmd int, data string) []byte {
	b := append([]byte{1, byte(len(data) + 43), seq, byte(cmd)}, []byte(data)...)
	b = append(b, 4, 128, 128, 192, 128, 128, 128, 5)
	b = append(b, nibble(checksum(b[1:]))...)
	return append(b, 3)
}

type daisyEmulator struct {
	buyerReplies          []string
	fixedStatus           bool
	statusMultiplier      int64
	data                  []byte
	open                  bool
	total, paid           int64
	items, number, fiscal int
	calls                 map[int]int
	fail                  int
	executeFailure        bool
	readError             bool
	product               PLUProduct
	writes                []string
}

func newDaisyEmulator() *daisyEmulator {
	return &daisyEmulator{number: 9, calls: map[int]int{}, product: PLUProduct{Code: "1", Name: "VSH", Price: "12.34", VATGroup: 5, Department: 1, Group: 1, PriceType: 0, Unit: 1, Stock: "1.000"}}
}
func (e *daisyEmulator) connect(d Device) (*client, error) {
	e.readError = false
	return &client{daisy: true, port: e, seq: 32, timeout: time.Second, encoding: d.Encoding}, nil
}
func (e *daisyEmulator) SetReadTimeout(time.Duration) error { return nil }
func (e *daisyEmulator) Close() error                       { return nil }
func (e *daisyEmulator) Read(b []byte) (int, error) {
	if e.readError {
		e.readError = false
		return 0, io.ErrUnexpectedEOF
	}
	n := copy(b, e.data)
	e.data = e.data[n:]
	return n, nil
}
func (e *daisyEmulator) Write(b []byte) (int, error) {
	cmd := int(b[3])
	payload := string(b[4 : len(b)-6])
	e.calls[cmd]++
	e.writes = append(e.writes, fmt.Sprintf("%d:%s", cmd, payload))
	failure := cmd == e.fail
	out := ""
	if !failure || e.executeFailure {
		switch cmd {
		case 90:
			out = "1.00 010118 1200,ABCD,0000,9,DAISY001"
		case 128:
			out = "384,24,9,5, ,0,A,2,32,32,30,8,0,13,0,104,30000,1,1,1,20,12,0,0,0"
		case 196:
			out = "buc\t3"
		case 97:
			out = "21.00,11.00,0.00,0.00"
		case 76:
			flag := 0
			if e.open {
				flag = 1
			}
			out = fmt.Sprintf("%d,%d,%s,%s,%s", flag, e.items, amount(e.total), amount(e.paid), amount(e.total-e.paid))
			if e.fixedStatus {
				total := e.total
				if e.statusMultiplier > 0 {
					total *= e.statusMultiplier
				}
				out = fmt.Sprintf("%d,%d,%012d,%012d,%012d", flag, e.items, total, e.paid, total-e.paid)
				// Compact M omits the remainder until the first payment.
				if e.open && e.paid == 0 {
					out = out[:strings.LastIndex(out, ",")]
				}
			}
		case 110:
			out = "0,0,0,0,0002,000010,0000000000"
		case 113:
			out = strconv.Itoa(e.number)
			if e.fixedStatus {
				out = fmt.Sprintf("%06d,%06d", e.number, e.fiscal)
			}
		case 64:
			out = "2,0.00,0.00,0.00,0.00,0.00,010118"
		case 131:
			if payload == "R1" {
				out = "P,1,Servicii medicale\n ,0.00,0,0.00,0,0.00,8,1"
			} else {
				out = "F"
			}
		case 152:
			if len(e.buyerReplies) > 0 {
				out = e.buyerReplies[0]
				e.buyerReplies = e.buyerReplies[1:]
				break
			}
			out = payload[1:] + "\tClient\tAdresa"
		case 48:
			e.open = true
			e.items = 0
			e.total = 0
			e.paid = 0
			out = fmt.Sprintf("%d,%d", e.number, e.fiscal)
		case 54, 57:
		case 138:
			parts := strings.Split(payload, "@")
			qty := strings.Split(parts[0], "*")[1]
			p, _ := scaled(parts[1], 2, 999999999)
			q, _ := scaled(qty, 3, 99999999)
			e.total += (p*q + 500) / 1000
			e.items++
		case 58:
			sale, price, override := strings.Cut(payload, "@")
			if !override {
				price = e.product.Price
			}
			parts := strings.Split(sale, "*")
			q, _ := scaled(parts[1], 3, 99999999)
			p, _ := scaled(price, 2, 999999999)
			e.total += (p*q + 500) / 1000
			e.items++
		case 53:
			e.paid = e.total
			out = "D0.00"
		case 56:
			e.open = false
			e.number++
			e.fiscal++
			out = fmt.Sprintf("%d,%d", e.number, e.fiscal)
		case 130:
			e.open = false
			e.total = 0
			e.paid = 0
			e.number++
			out = fmt.Sprintf("%d,%d", e.number, e.fiscal)
		case 107:
			switch {
			case payload == "F0" || payload == "R1":
				p := e.product
				out = fmt.Sprintf("P,%s,0101181200, ,%s,0.000,0.00,%s\n%s,%d,1,%s", p.Code, p.Price, p.Name, p.Barcodes[0], p.Department, p.Stock)
			case payload == "N":
				out = "F"
			case strings.HasPrefix(payload, "P"):
				parts := strings.SplitN(payload[2:], ",", 3)
				tail := strings.SplitN(parts[2], "\n", 2)
				e.product.Code = parts[0]
				e.product.Price = parts[1]
				e.product.Name = tail[0]
				out = "P,29999"
			default:
				out = "F"
			}
		default:
			return 0, fmt.Errorf("unimplemented Daisy command %d", cmd)
		}
	}
	if failure {
		e.fail = 0
		e.readError = true
		return len(b), nil
	}
	e.data = daisyReply(b[2], cmd, out)
	return len(b), nil
}
func TestDaisyWire(t *testing.T) {
	b, err := daisyFrame(32, 48, []byte("1,0001,1"))
	if err != nil || b[1] != 44 || b[3] != 48 {
		t.Fatal(b, err)
	}
	r := daisyReply(32, 54, "")
	if _, err = parseDaisyFrame(r, 32, 54); err != nil {
		t.Fatal(err)
	}
	r[len(r)-3] ^= 1
	if _, err = parseDaisyFrame(r, 32, 54); err == nil {
		t.Fatal("checksum accepted")
	}
}
func TestDaisyReceiptsAndRecovery(t *testing.T) {
	for _, plu := range []bool{false, true} {
		for _, fail := range []bool{false, true} {
			for _, executed := range []bool{false, true} {
				t.Run(fmt.Sprintf("plu%t_fail%t_exec%t", plu, fail, executed), func(t *testing.T) {
					d := daisyDevice()
					r := testReceipt()
					if plu {
						d.Mode = "cash-register"
						r = pluReceipt()
					}
					path := filepath.Join(t.TempDir(), "cash.db")
					e, err := Open(path, []Device{d})
					if err != nil {
						t.Fatal(err)
					}
					defer func() { e.Close() }()
					sim := newDaisyEmulator()
					e.open = sim.connect
					sale := 138
					if plu {
						sale = 58
					}
					if fail {
						sim.fail = sale
						sim.executeFailure = executed
					}
					out, err := e.Print(context.Background(), "owner", r)
					if err != nil {
						t.Fatal(err)
					}
					if fail {
						if out.State != "unknown" {
							t.Fatal(out)
						}
						e.Close()
						e, err = Open(path, []Device{d})
						if err != nil {
							t.Fatal(err)
						}
						e.open = sim.connect
						if _, err = e.BeginAction("owner", out.ID, "recover"); err != nil {
							t.Fatal(err)
						}
						out, err = e.Recover(context.Background(), "owner", out.ID)
					}
					if err != nil || out.State != "completed" || sim.items != 1 || sim.calls[48] != 1 || out.Fiscal.FiscalNumber != 1 {
						t.Fatal(out, err, sim.calls)
					}
					if _, err = e.Print(context.Background(), "owner", r); err != nil || sim.calls[48] != 1 {
						t.Fatal("duplicate", err)
					}
				})
			}
		}
	}
}
func TestDaisyDepartmentsAndCatalogue(t *testing.T) {
	d := daisyDevice()
	e, err := Open(filepath.Join(t.TempDir(), "cash.db"), []Device{d})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	sim := newDaisyEmulator()
	e.open = sim.connect
	var diagnostics strings.Builder
	depts, err := e.Departments(context.Background(), d.ID, func(format string, args ...interface{}) { fmt.Fprintf(&diagnostics, format+"\n", args...) })
	for _, marker := range []string{"stage=start", "stage=connected", "command=128", "command=131", "payload=\"R1\"", "hex=", "stage=parsed", "stage=unit", "stage=finish departments=1"} {
		if !strings.Contains(diagnostics.String(), marker) {
			t.Fatalf("missing diagnostic %s: %s", marker, diagnostics.String())
		}
	}
	if err != nil || len(depts) != 1 || depts[0].VATGroup != 5 || depts[0].Name != "Servicii medicale" {
		t.Fatal(depts, err)
	}
	page, err := e.Catalog(context.Background(), d.ID, 1, 100)
	if err != nil || len(page.Products) != 1 || page.Products[0].Unit != 1 {
		t.Fatal(page, err)
	}
	p := page.Products[0]
	want := p
	want.Price = "20.00"
	out, err := e.PublishProduct(context.Background(), d.ID, PublishRequest{Confirm: true, Expected: &p, Product: want})
	if err != nil || out.State != "confirmed" {
		t.Fatal(out, err)
	}
}
func TestDaisyCancellationAndLostClose(t *testing.T) {
	for _, closeLost := range []bool{false, true} {
		d := daisyDevice()
		e, err := Open(filepath.Join(t.TempDir(), "cash.db"), []Device{d})
		if err != nil {
			t.Fatal(err)
		}
		sim := newDaisyEmulator()
		e.open = sim.connect
		sim.fail = 138
		if closeLost {
			sim.fail = 56
			sim.executeFailure = true
		}
		out, err := e.Print(context.Background(), "owner", testReceipt())
		if err != nil || out.State != "unknown" {
			t.Fatal(out, err)
		}
		if closeLost {
			e.BeginAction("owner", out.ID, "recover")
			_, err = e.Recover(context.Background(), "owner", out.ID)
			if err == nil || sim.calls[48] != 1 {
				t.Fatal("ambiguous close replay", err)
			}
		} else {
			e.BeginAction("owner", out.ID, "cancel")
			out, err = e.Cancel(context.Background(), "owner", out.ID)
			if err != nil || out.State != "cancelled" || sim.calls[130] != 1 {
				t.Fatal(out, err)
			}
		}
		e.Close()
	}
}

func TestDaisyPLUReadLineEndings(t *testing.T) {
	for _, separator := range []string{"\n", "\r\n"} {
		t.Run(fmt.Sprintf("%q", separator), func(t *testing.T) {
			sim := newDaisyEmulator()
			c, err := sim.connect(daisyDevice())
			if err != nil {
				t.Fatal(err)
			}
			defer c.port.Close()
			c.daisy = true
			raw := "P,1,0101181200, ,20.00,0.000,0.00,Servicii, medicale" + separator + ",1,1,1.000" + separator
			product, err := c.daisyProduct(context.Background(), raw)
			if err != nil {
				t.Fatal(err)
			}
			parsed, err := parseProduct(productFields(product))
			if err != nil {
				t.Fatal(err)
			}
			if parsed.Name != "Servicii, medicale" {
				t.Fatalf("name altered: %q", parsed.Name)
			}
		})
	}
}

func TestDaisyUnnamedPLUOnlySkippedForListing(t *testing.T) {
	sim := newDaisyEmulator()
	sim.product.Name = ""
	sim.product.Price = "0.00"
	c, err := sim.connect(daisyDevice())
	if err != nil {
		t.Fatal(err)
	}
	defer c.port.Close()
	ctx := context.Background()
	page, err := c.listCatalog(ctx, 1, 100)
	if err != nil || page.Total != 0 || len(page.Products) != 0 || strings.Join(page.SkippedUnnamed, ",") != "1" {
		t.Fatal(page, err)
	}
	if _, err := readCatalog(ctx, c.command, 1, 1); err == nil {
		t.Fatal("publication must not treat an occupied code as free")
	}
	sim.product.Price = "1.00"
	if _, err := c.listCatalog(ctx, 1, 100); err == nil {
		t.Fatal("unnamed priced product silently skipped")
	}
}

func TestDaisyPLUManualPrice(t *testing.T) {
	d := daisyDevice()
	d.Mode = "cash-register"
	r := pluReceipt()
	r.Items[0].Quantity = "2"
	for _, price := range []string{"0", "-1", "1.234"} {
		r.Items[0].UnitPrice = price
		if validateReceiptInput(d, r) == nil {
			t.Fatalf("accepted %q", price)
		}
	}
	r.Items[0].UnitPrice = "25.5"
	sim := newDaisyEmulator()
	sim.product.Price = "0.00"
	e, err := Open(filepath.Join(t.TempDir(), "cash.db"), []Device{d})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	e.open = sim.connect
	sim.fixedStatus = true
	sim.total, sim.paid = 80000, 80000
	sim.fail = 58
	ctx := context.Background()
	out, err := e.Print(ctx, "owner", r)
	if err != nil || out.State != "unknown" {
		t.Fatal(out, err)
	}
	sim.fail = 0
	if _, err = e.BeginAction("owner", out.ID, "recover"); err != nil {
		t.Fatal(err)
	}
	out, err = e.Recover(ctx, "owner", out.ID)
	if err != nil || out.State != "completed" || sim.paid != 5100 || sim.items != 1 || sim.product.Price != "0.00" || !strings.Contains(strings.Join(sim.writes, " "), "58:1*2.000@25.50") {
		t.Fatal(out, err, sim.writes)
	}
}

func TestDaisyStatusAmount(t *testing.T) {
	for s, want := range map[string]int64{"000000080000": 80000, "000000000100": 100, "000000000001": 1, "000000000000": 0, "1.00": 100, "800.00": 80000} {
		if got, err := daisyStatusAmount(s); err != nil || got != want {
			t.Fatal(s, got, err)
		}
	}
	for _, s := range []string{"100", "00000000001x", "-00000000001", "999999999999"} {
		if _, err := daisyStatusAmount(s); err == nil {
			t.Fatal(s)
		}
	}
	if _, err := daisyAmount("000000080000"); err == nil {
		t.Fatal("ambiguous PLU price accepted")
	}
}
func TestDaisyStatusMismatchBlocksPayment(t *testing.T) {
	d := daisyDevice()
	d.Mode = "cash-register"
	e, err := Open(filepath.Join(t.TempDir(), "cash.db"), []Device{d})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	sim := newDaisyEmulator()
	sim.fixedStatus = true
	sim.statusMultiplier = 100
	e.open = sim.connect
	r := pluReceipt()
	r.Items[0].UnitPrice = "1.00"
	out, err := e.Print(context.Background(), "owner", r)
	if err != nil || out.State != "unknown" || sim.calls[58] != 1 || sim.calls[53] != 0 || sim.calls[56] != 0 {
		t.Fatal(out, err, sim.calls)
	}
}

func TestDaisyDocumentNumber(t *testing.T) {
	for raw, want := range map[string]int{"0": 0, " 000042 ": 42, "000002,000000": 2, "000007,000003": 7} {
		if got, err := daisyDocumentNumber(raw); err != nil || got != want {
			t.Errorf("%q: got %d, %v; want %d", raw, got, err, want)
		}
	}
	for _, raw := range []string{"", "-1", "+1", ",1", "2,", "2,-1", "2,x", "2,0,1", "2,99999999999999999999999"} {
		if _, err := daisyDocumentNumber(raw); err == nil {
			t.Errorf("accepted invalid response %q", raw)
		}
	}
}

func TestDaisyMissingPasswordBeforeOpening(t *testing.T) {
	d := daisyDevice()
	d.Password = ""
	if err := daisyPreflight(context.Background(), d, nil, testReceipt()); err == nil || !strings.Contains(err.Error(), "parola") {
		t.Fatal("expected password error before device access")
	}
}

// Reproduce a legacy empty-password checkpoint without sending anything
// to hardware. A changed document counter must still prevent a second open.
func TestDaisyRecoverMissingPasswordPLU(t *testing.T) {
	for _, changed := range []bool{false, true} {
		d := daisyDevice()
		d.Mode = "cash-register"
		sim := newDaisyEmulator()
		sim.product.Price = "0.00"
		sim.fail = 48
		e, err := Open(filepath.Join(t.TempDir(), "cash.db"), []Device{d})
		if err != nil {
			t.Fatal(err)
		}
		defer e.Close()
		e.open = sim.connect
		r := pluReceipt()
		r.Items[0].Quantity = "1"
		r.Items[0].UnitPrice = "1.00"
		ctx := context.Background()
		o, err := e.Print(ctx, "owner", r)
		if err != nil || o.State != "unknown" {
			t.Fatal(o, err)
		}
		if _, err = e.db.Exec("UPDATE cash_operations SET checkpoint=json_remove(checkpoint,'$.device.password') WHERE id=?", o.ID); err != nil {
			t.Fatal(err)
		}
		sim.fail = 0
		if changed {
			sim.number++
		}
		opens := sim.calls[48]
		if _, err = e.BeginAction("owner", o.ID, "recover"); err != nil {
			t.Fatal(err)
		}
		o, err = e.Recover(ctx, "owner", o.ID)
		if changed {
			if err == nil || sim.calls[48] != opens {
				t.Fatal("replayed after changed document number")
			}
		} else if err != nil || o.State != "completed" || sim.paid != 100 || sim.items != 1 || sim.calls[56] != 1 || !strings.Contains(strings.Join(sim.writes, " "), "58:1*1.000@1.00") {
			t.Fatal(o, err, sim.paid)
		}
	}
}

// Exercise the real Compact M sequence without touching a serial device.
func TestDaisyCompactCashSequence(t *testing.T) {
	d := daisyDevice()
	d.Mode = "cash-register"
	sim := newDaisyEmulator()
	sim.fixedStatus = true
	sim.product.Price = "0.00"
	e, err := Open(filepath.Join(t.TempDir(), "cash.db"), []Device{d})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	e.open = sim.connect
	r := pluReceipt()
	r.Payment = "cash"
	r.Items[0].Quantity = "1"
	r.Items[0].UnitPrice = "1.00"
	o, err := e.Print(context.Background(), "owner", r)
	if err != nil || o.State != "completed" || sim.paid != 100 || sim.calls[58] != 1 || sim.calls[53] != 1 || sim.calls[56] != 1 {
		t.Fatal(o, err)
	}
	open := false
	for _, write := range sim.writes {
		code, _, _ := strings.Cut(write, ":")
		switch code {
		case "48":
			open = true
		case "56":
			open = false
		case "64", "107", "196":
			if open {
				t.Fatalf("command %s forbidden during sale", code)
			}
		case "53":
			if write != "53:\t" {
				t.Fatal("expected cash settlement")
			}
		}
	}
}

// Compact M accepts the service label as fiscal text followed by a
// department sale. Department and unit queries must precede the opening.
func TestDaisyCompactPrinterCash(t *testing.T) {
	d := daisyDevice()
	d.Mode = "fiscal-printer"
	sim := newDaisyEmulator()
	sim.fixedStatus = true
	e, err := Open(filepath.Join(t.TempDir(), "cash.db"), []Device{d})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	e.open = sim.connect
	r := testReceipt()
	r.Payment = "cash"
	r.Items = []Item{{Name: "Consultatie endocrinologie", Quantity: "1", UnitPrice: "1.00", VATGroup: 5}}
	o, err := e.Print(context.Background(), "owner", r)
	if err != nil || o.State != "completed" || sim.paid != 100 || sim.calls[58] != 0 || sim.calls[138] != 1 || sim.calls[56] != 1 {
		t.Fatal(o, err)
	}
	opened := false
	for _, write := range sim.writes {
		code, _, _ := strings.Cut(write, ":")
		switch code {
		case "48":
			opened = true
		case "56":
			opened = false
		case "131", "196":
			if opened {
				t.Fatalf("command %s inside receipt", code)
			}
		case "54":
			if write != "54:"+r.Items[0].Name {
				t.Fatal("incorrect label")
			}
		case "138":
			if write != "138:1*1.000@1.00" {
				t.Fatal("incorrect department sale")
			}
		}
	}
}

func TestDaisyBuyerAndFileReference(t *testing.T) {
	d := daisyDevice()
	r := testReceipt()
	r.FiscalCode = "RO28271000"
	r.Comments = []string{"ID fisa: 26200"}
	cmds, err := receiptCommands(d, r)
	if err != nil || len(cmds) < 3 || cmds[1] != (command{57, r.FiscalCode}) || cmds[2] != (command{54, r.Comments[0]}) {
		t.Fatal("buyer or file reference missing", err)
	}
	for _, invalid := range []string{"RO", "RO1X", "RO1\t2", "RO-1"} {
		r.FiscalCode = invalid
		if _, err := receiptCommands(d, r); err == nil {
			t.Fatal("accepted malformed CIF")
		}
	}
}

// Simulate the Compact M buyer directory. A mistaken P command on an
// existing key would erase its details, so verify the exact wire order.
func TestDaisyBuyerDirectory(t *testing.T) {
	const key = "RO28271000"
	for _, mode := range []string{"fiscal-printer", "cash-register"} {
		for _, tc := range []struct {
			name, cui string
			replies   []string
			want      string
			success   bool
		}{
			{"empty", "", nil, "", true},
			{"existing", key, []string{key + "\tClient\tAdresa"}, "R", true},
			{"missing", key, []string{"F", "P", key + "\t\t"}, "RPR", true},
			{"refused", key, []string{"F", "F"}, "RP", false},
			{"wrong-key", key, []string{"F", "P", "28271000\t\t"}, "RPR", false},
			{"missing-after-write", key, []string{"F", "P", "F"}, "RPR", false},
			{"malformed", key, []string{"?"}, "R", false},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				d := daisyDevice()
				d.Mode = mode
				r := testReceipt()
				if mode == "cash-register" {
					r = pluReceipt()
				}
				r.FiscalCode = tc.cui
				sim := newDaisyEmulator()
				sim.buyerReplies = tc.replies
				e, err := Open(filepath.Join(t.TempDir(), "cash.db"), []Device{d})
				if err != nil {
					t.Fatal(err)
				}
				defer e.Close()
				e.open = sim.connect
				o, err := e.Print(context.Background(), "owner", r)
				if err != nil {
					t.Fatal(err)
				}
				var seq string
				opened := false
				for _, w := range sim.writes {
					if strings.HasPrefix(w, "48:") {
						opened = true
					}
					if strings.HasPrefix(w, "152:") {
						if opened || len(w) < 5 || w[5:] != key {
							t.Fatal("unexpected buyer command", w)
						}
						seq += w[4:5]
					}
					if strings.HasPrefix(w, "57:") && w != "57:"+key {
						t.Fatal("wrong buyer")
					}
				}
				if seq != tc.want {
					t.Fatalf("got %q want %q", seq, tc.want)
				}
				if !tc.success {
					if o.State != "not_sent" || opened || sim.calls[57] != 0 {
						t.Fatal("failed verification opened receipt", o)
					}
				} else if o.State != "completed" || sim.calls[48] != 1 || (sim.calls[57] == 1) != (tc.cui != "") {
					t.Fatal(o)
				}
			})
		}
	}
}
