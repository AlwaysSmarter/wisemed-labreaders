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
		case 113:
			out = strconv.Itoa(e.number)
		case 64:
			out = "2,0.00,0.00,0.00,0.00,0.00,010118"
		case 131:
			if payload == "R1" {
				out = "P,1,Servicii medicale\n ,0.00,0,0.00,0,0.00,8,1"
			} else {
				out = "F"
			}
		case 152:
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
			parts := strings.Split(payload, "*")
			q, _ := scaled(parts[1], 3, 99999999)
			p, _ := scaled(e.product.Price, 2, 999999999)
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
