// Datecs extended Romanian protocol, ported from the author's old-src/datecs.
// Connections, sequence numbers and receipt transactions are device-local.
package cashregister

import (
	"context"
	"errors"
	"fmt"
	"go.bug.st/serial"
	"golang.org/x/text/encoding/charmap"
	"io"
	"strconv"
	"strings"
	"time"
)

type wirePort interface {
	io.ReadWriteCloser
	SetReadTimeout(time.Duration) error
}
type client struct {
	daisy    bool
	catalog  []PLUProduct
	cursor   int
	port     wirePort
	seq      byte
	timeout  time.Duration
	encoding string
}
type response struct {
	fields []string
	status []byte
}

func nibble(n int) []byte {
	return []byte{byte(n>>12&15) + 48, byte(n>>8&15) + 48, byte(n>>4&15) + 48, byte(n&15) + 48}
}
func number(b []byte) (int, error) {
	n := 0
	for _, v := range b {
		if v < 48 || v > 63 {
			return 0, errors.New("invalid frame digits")
		}
		n = n*16 + int(v-48)
	}
	return n, nil
}
func checksum(b []byte) int {
	n := 0
	for _, v := range b {
		n += int(v)
	}
	return n & 65535
}
func frame(seq byte, cmd int, data []byte) ([]byte, error) {
	if seq < 32 || len(data) > 213 {
		return nil, errors.New("invalid sequence or payload exceeds 213 encoded bytes")
	}
	b := []byte{1}
	b = append(b, nibble(len(data)+42)...)
	b = append(b, seq)
	b = append(b, nibble(cmd)...)
	b = append(b, data...)
	b = append(b, 5)
	b = append(b, nibble(checksum(b[1:]))...)
	b = append(b, 3)
	return b, nil
}
func parseFrame(b []byte, seq byte, cmd int) (response, error) {
	var r response
	if len(b) < 25 || len(b) > 4096 || b[0] != 1 || b[len(b)-1] != 3 {
		return r, errors.New("invalid frame size/envelope")
	}
	n, e := number(b[1:5])
	if e != nil || n != len(b)-6+32 {
		return r, errors.New("invalid frame length")
	}
	c, e := number(b[6:10])
	if e != nil || c != cmd || b[5] != seq {
		return r, errors.New("reply command/sequence mismatch")
	}
	end := len(b) - 6
	sep := end - 9
	if b[end] != 5 || b[sep] != 4 {
		return r, errors.New("invalid status boundary")
	}
	sum, e := number(b[end+1 : end+5])
	if e != nil || sum != checksum(b[1:end+1]) {
		return r, errors.New("invalid checksum")
	}
	r.status = append([]byte(nil), b[sep+1:end]...)
	for _, s := range r.status {
		if s < 128 {
			return r, errors.New("invalid status byte")
		}
	}
	r.fields = strings.Split(strings.TrimSuffix(string(b[10:sep]), "\t"), "\t")
	if len(r.fields) == 0 || r.fields[0] == "" {
		return r, errors.New("empty device result")
	}
	code, e := strconv.Atoi(r.fields[0])
	if e != nil {
		return r, errors.New("invalid device result")
	}
	if code != 0 {
		return r, fmt.Errorf("Datecs error %d", code)
	}
	if r.status[0]&0x33 != 0 || r.status[1]&3 != 0 || r.status[2]&5 != 0 || r.status[4]&0x71 != 0 {
		if r.status[2]&1 != 0 {
			return r, fmt.Errorf("Lipsă hârtie: introduceți rola, apoi solicitați recuperarea operației (status % X)", r.status)
		}
		return r, fmt.Errorf("Datecs device status % X", r.status)
	}
	return r, nil
}
func (c *client) encode(s string) ([]byte, error) {
	if c.encoding == "utf-8" {
		return []byte(s), nil
	}
	s = strings.NewReplacer("ș", "ş", "ț", "ţ", "Ș", "Ş", "Ț", "Ţ").Replace(s)
	return charmap.Windows1250.NewEncoder().Bytes([]byte(s))
}
func (c *client) command(ctx context.Context, cmd int, data string) (response, error) {
	if c.daisy && cmd == 107 {
		return c.daisyPLU(ctx, data)
	}
	return c.wireCommand(ctx, cmd, data)
}
func (c *client) wireCommand(ctx context.Context, cmd int, data string) (response, error) {
	var empty response
	payload, e := c.encode(data)
	if e != nil {
		return empty, fmt.Errorf("text cannot be encoded: %w", e)
	}
	c.seq++
	if c.seq < 32 {
		c.seq = 32
	}
	makeFrame := frame
	if c.daisy {
		makeFrame = daisyFrame
	}
	b, e := makeFrame(c.seq, cmd, payload)
	if e != nil {
		return empty, e
	}
	if e = ctx.Err(); e != nil {
		return empty, e
	}
	// Never replay fiscal commands after a timeout, NAK or corrupt response.
	if n, e := c.port.Write(b); e != nil {
		return empty, e
	} else if n != len(b) {
		return empty, io.ErrShortWrite
	}
	deadline := time.Now().Add(c.timeout)
	buf := []byte{}
	one := make([]byte, 1)
	for time.Now().Before(deadline) {
		if e = ctx.Err(); e != nil {
			return empty, e
		}
		n, e := c.port.Read(one)
		if e != nil {
			return empty, e
		}
		if n == 0 {
			continue
		}
		v := one[0]
		if len(buf) == 0 {
			if v == 0x15 {
				return empty, errors.New("device rejected frame (NAK)")
			}
			if v != 1 {
				continue
			}
		}
		buf = append(buf, v)
		if len(buf) > 4096 {
			return empty, errors.New("oversized response")
		}
		if v == 3 {
			parse := parseFrame
			if c.daisy {
				parse = parseDaisyFrame
			}
			r, e := parse(buf, c.seq, cmd)
			if e != nil {
				return r, e
			}
			if c.encoding != "utf-8" {
				for i, f := range r.fields {
					v, _ := charmap.Windows1250.NewDecoder().Bytes([]byte(f))
					r.fields[i] = string(v)
				}
			}
			if c.daisy {
				raw, _ := daisyRaw(r)
				switch cmd {
				case 48, 56, 130:
					parts := strings.Split(raw, ",")
					if len(parts) != 2 {
						return r, fmt.Errorf("invalid Daisy receipt confirmation")
					}
					for _, part := range parts {
						n, err := strconv.Atoi(part)
						if err != nil || n < 0 {
							return r, fmt.Errorf("invalid Daisy receipt counter")
						}
					}
				case 53:
					if len(raw) < 2 || (raw[0] != 'D' && raw[0] != 'R') {
						return r, fmt.Errorf("Daisy payment refused: %s", raw)
					}
				case 54, 57, 58, 138:
					if raw != "" {
						return r, fmt.Errorf("unexpected Daisy acknowledgement: %s", raw)
					}
				}
			}
			return r, nil
		}
	}
	return empty, errors.New("Fiscal device response timeout; outcome may be unknown")
}
func openClient(d Device) (*client, error) {
	parity := map[string]serial.Parity{"none": serial.NoParity, "even": serial.EvenParity, "odd": serial.OddParity}
	stops := map[string]serial.StopBits{"1": serial.OneStopBit, "1.5": serial.OnePointFiveStopBits, "2": serial.TwoStopBits}
	p, e := serial.Open(d.Port, &serial.Mode{BaudRate: d.BaudRate, DataBits: d.DataBits, Parity: parity[d.Parity], StopBits: stops[d.StopBits]})
	if e != nil {
		return nil, e
	}
	if e = p.SetReadTimeout(100 * time.Millisecond); e != nil {
		p.Close()
		return nil, e
	}
	p.ResetInputBuffer()
	// Random startup sequence avoids always reusing the device's last sequence.
	return &client{daisy: d.Type == "daisy-ro", port: p, seq: byte(32 + time.Now().UnixNano()%223), timeout: time.Duration(d.TimeoutMS) * time.Millisecond, encoding: d.Encoding}, nil
}

type VAT struct {
	Group   int    `json:"group"`
	Rate    string `json:"rate"`
	Enabled bool   `json:"enabled"`
}
type Identity struct {
	Model    string `json:"model"`
	Firmware string `json:"firmware"`
	Serial   string `json:"serial"`
	VAT      []VAT  `json:"vat"`
	Status   []byte `json:"status"`
}

func (c *client) probe(ctx context.Context) (Identity, error) {
	if c.daisy {
		return c.daisyProbe(ctx)
	}
	var out Identity
	r, e := c.command(ctx, 90, "\t")
	if e != nil {
		return out, e
	}
	if len(r.fields) < 8 {
		return out, errors.New("unsupported Datecs diagnostic response")
	}
	out.Model = r.fields[1]
	out.Firmware = r.fields[2]
	out.Serial = r.fields[7]
	out.Status = r.status
	r, e = c.command(ctx, 50, "")
	if e != nil {
		return out, e
	}
	if len(r.fields) < 10 {
		return out, errors.New("unsupported Romanian VAT response")
	}
	for i := 1; i <= 7; i++ {
		rate := r.fields[i+1]
		v, e := strconv.ParseFloat(rate, 64)
		if e != nil {
			return out, fmt.Errorf("invalid VAT group %d", i)
		}
		out.VAT = append(out.VAT, VAT{i, rate, v >= 0 && v < 100})
	}
	return out, nil
}
