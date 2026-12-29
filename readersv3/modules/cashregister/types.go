package cashregister

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

type Device struct {
	Department int    `json:"department,omitempty" yaml:"department"`
	Model      string `json:"model,omitempty" yaml:"model"`
	Mode       string `json:"mode,omitempty" yaml:"mode"`
	LongNames  string `json:"long_names,omitempty" yaml:"long_names"`
	ID         string `json:"id" yaml:"id"`
	Name       string `json:"name" yaml:"name"`
	Type       string `json:"type" yaml:"type"`
	Port       string `json:"port" yaml:"port"`
	BaudRate   int    `json:"baud_rate" yaml:"baud_rate"`
	DataBits   int    `json:"data_bits" yaml:"data_bits"`
	Parity     string `json:"parity" yaml:"parity"`
	StopBits   string `json:"stop_bits" yaml:"stop_bits"`
	Encoding   string `json:"encoding" yaml:"encoding"`
	TimeoutMS  int    `json:"timeout_ms" yaml:"timeout_ms"`
	VATGroup   int    `json:"vat_group" yaml:"vat_group"`
	Operator   int    `json:"operator" yaml:"operator"`
	Password   string `json:"password,omitempty" yaml:"password"`
	POS        int    `json:"pos" yaml:"pos"`
	Enabled    bool   `json:"enabled" yaml:"enabled"`
}

var identifier = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

func validText(s string, max int) bool {
	if len(s) > max {
		return false
	}
	for _, r := range s {
		if r < 32 || r == 127 {
			return false
		}
	}
	return true
}
func validateDevices(ds []Device) error {
	if len(ds) > 32 {
		return fmt.Errorf("maximum 32 cash registers")
	}
	ids, names, ports := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, d := range ds {
		if !identifier.MatchString(d.ID) || strings.TrimSpace(d.Name) == "" || !validText(d.Name, 128) {
			return fmt.Errorf("each device requires a unique ID and name")
		}
		if ids[d.ID] || names[strings.ToLower(d.Name)] {
			return fmt.Errorf("duplicate device ID or name")
		}
		ids[d.ID] = true
		names[strings.ToLower(d.Name)] = true
		if _, err := modelProfile(d.Model); err != nil {
			return err
		}
		if d.Mode != "" && d.Mode != "fiscal-printer" && d.Mode != "cash-register" {
			return fmt.Errorf("invalid operating mode")
		}
		if d.LongNames != "" && d.LongNames != "truncate" && d.LongNames != "error" {
			return fmt.Errorf("invalid long_names policy")
		}
		if d.Type != "datecs-ro" && d.Type != "daisy-ro" {
			return fmt.Errorf("supported types: datecs-ro, daisy-ro")
		}
		if (d.Type == "daisy-ro") != (d.Model == "daisy-compact-m-ro") {
			return fmt.Errorf("model and protocol mismatch")
		}
		if d.Type == "daisy-ro" {
			if d.VATGroup > 5 || d.Operator > 20 || len(d.Password) > 6 || d.Department < 0 || d.Department > 200 {
				return fmt.Errorf("invalid Daisy operator, VAT group or department")
			}
			for _, ch := range d.Password {
				if ch < '0' || ch > '9' {
					return fmt.Errorf("Parola operatorului Daisy trebuie să conțină numai cifre; lasă câmpul gol dacă nu dorești să o modifici")
				}
			}
		}
		if strings.TrimSpace(d.Port) == "" || !validText(d.Port, 256) {
			return fmt.Errorf("serial port is required")
		}
		key := strings.ToLower(strings.TrimPrefix(d.Port, `\\.\`))
		if ports[key] {
			return fmt.Errorf("port %s already assigned", d.Port)
		}
		ports[key] = true
		switch d.BaudRate {
		case 1200, 2400, 4800, 9600, 19200, 38400, 57600, 115200:
		default:
			return fmt.Errorf("invalid baud rate")
		}
		if d.DataBits < 5 || d.DataBits > 8 {
			return fmt.Errorf("data bits must be 5–8")
		}
		if d.Parity != "none" && d.Parity != "even" && d.Parity != "odd" {
			return fmt.Errorf("invalid parity")
		}
		if d.StopBits != "1" && d.StopBits != "1.5" && d.StopBits != "2" {
			return fmt.Errorf("invalid stop bits")
		}
		if d.Encoding != "windows-1250" && d.Encoding != "utf-8" {
			return fmt.Errorf("invalid encoding")
		}
		if d.TimeoutMS < 500 || d.TimeoutMS > 30000 {
			return fmt.Errorf("timeout must be 500–30000 ms")
		}
		if d.VATGroup < 1 || d.VATGroup > 7 || d.Operator < 1 || d.Operator > 30 || d.POS < 1 || d.POS > 9999 || !validText(d.Password, 16) {
			return fmt.Errorf("invalid VAT group, operator, password or POS")
		}
	}
	return nil
}

type Item struct {
	PLU          string `json:"plu,omitempty"`
	Name         string `json:"name"`
	UnitPrice    string `json:"unit_price"`
	CatalogPrice string `json:"catalog_price,omitempty"` // Internal checkpoint for a Daisy price override.
	Quantity     string `json:"quantity"`
	Unit         string `json:"unit"`
	VATGroup     int    `json:"vat_group,omitempty"`
}
type Receipt struct {
	OperationID string   `json:"operation_id"`
	DeviceID    string   `json:"device_id"`
	FiscalCode  string   `json:"fiscal_code,omitempty"`
	Comments    []string `json:"comments,omitempty"`
	Items       []Item   `json:"items"`
	Payment     string   `json:"payment"`
}
type command struct {
	code int
	data string
}

var decimal = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)?$`)

func scaled(s string, places int, max int64) (int64, error) {
	if len(s) > 20 || !decimal.MatchString(s) {
		return 0, fmt.Errorf("invalid decimal %q", s)
	}
	parts := strings.Split(s, ".")
	f := ""
	if len(parts) == 2 {
		f = parts[1]
	}
	if len(f) > places {
		return 0, fmt.Errorf("too many decimal places")
	}
	f += strings.Repeat("0", places-len(f))
	v, e := strconv.ParseInt(parts[0]+f, 10, 64)
	if e != nil || v <= 0 || v > max {
		return 0, fmt.Errorf("amount/quantity out of range")
	}
	return v, nil
}
func amount(v int64) string { return fmt.Sprintf("%d.%02d", v/100, v%100) }
func receiptCommands(d Device, r Receipt) ([]command, error) {
	if d.Type == "daisy-ro" {
		return daisyReceiptCommands(d, r)
	}
	profile, err := modelProfile(d.Model)
	if err != nil {
		return nil, err
	}
	if !profile.ReceiptSupported {
		return nil, fmt.Errorf("model %s: receipt protocol not implemented", profile.Label)
	}
	if !identifier.MatchString(r.OperationID) || len(r.Items) == 0 || len(r.Items) > 500 || len(r.Comments) > 20 || !validText(r.FiscalCode, 32) {
		return nil, fmt.Errorf("invalid receipt ID, items, comments or fiscal code")
	}
	payment := 0
	switch r.Payment {
	case "cash":
	case "card":
		payment = 1
	default:
		return nil, fmt.Errorf("payment must be cash or card")
	}
	commands := []command{{48, fmt.Sprintf("%d\t%s\t%d\t\t%s\t", d.Operator, d.Password, d.POS, r.FiscalCode)}}
	for _, s := range r.Comments {
		if !validText(s, 128) {
			return nil, fmt.Errorf("invalid comment")
		}
		commands = append(commands, command{54, s + "\t0\t0\t0\t0\t0\t"})
	}
	total := int64(0)
	for index, i := range r.Items {
		name, err := itemName(d, i.Name)
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", index+1, err)
		}
		i.Name = name
		if strings.TrimSpace(i.Name) == "" || !validText(i.Name, 4096) || !validText(i.Unit, 8) {
			return nil, fmt.Errorf("invalid item name/unit")
		}
		p, e := scaled(i.UnitPrice, 2, 999999999)
		if e != nil {
			return nil, e
		}
		q, e := scaled(i.Quantity, 3, 999999999)
		if e != nil {
			return nil, e
		}
		line := (p*q + 500) / 1000
		if line == 0 || line > 999999999 {
			return nil, fmt.Errorf("line total out of range")
		}
		total += line
		if total > 999999999 {
			return nil, fmt.Errorf("receipt total out of range")
		}
		group := i.VATGroup
		if group == 0 {
			group = d.VATGroup
		}
		if group < 1 || group > 7 {
			return nil, fmt.Errorf("invalid item VAT group")
		}
		if i.PLU != "" {
			if _, err := pluCode(i.PLU); err != nil {
				return nil, err
			}
			commands = append(commands, command{58, fmt.Sprintf("%s\t%d.%03d\t\t0\t\t", i.PLU, q/1000, q%1000)})
		} else {
			commands = append(commands, command{49, fmt.Sprintf("%s\t%d\t%s\t%d.%03d\t0\t\t1\t%s\t", i.Name, group, amount(p), q/1000, q%1000, i.Unit)})
		}
	}
	commands = append(commands, command{53, fmt.Sprintf("%d\t%s\t", payment, amount(total))}, command{56, ""})
	c := client{encoding: d.Encoding}
	for _, cmd := range commands {
		b, e := c.encode(cmd.data)
		if e != nil {
			return nil, e
		}
		if _, e = frame(32, cmd.code, b); e != nil {
			return nil, e
		}
	}
	return commands, nil
}

func samePort(a, b string) bool {
	return strings.EqualFold(strings.TrimPrefix(a, `\\.\`), strings.TrimPrefix(b, `\\.\`))
}

// itemName applies model limits after encoding, without splitting characters.
func itemName(d Device, name string) (string, error) {
	profile, err := modelProfile(d.Model)
	if err != nil {
		return "", err
	}
	if !validText(name, 4096) {
		return "", fmt.Errorf("invalid item name")
	}
	c := client{encoding: d.Encoding}
	encoded, err := c.encode(name)
	if err != nil {
		return "", err
	}
	if len(encoded) <= profile.NameBytes && len([]rune(name)) <= profile.NameCharacters {
		return name, nil
	}
	if d.LongNames == "error" {
		return "", fmt.Errorf("model %s: item name exceeds %d characters / %d encoded bytes", profile.Label, profile.NameCharacters, profile.NameBytes)
	}
	end, count := 0, 0
	for _, r := range name {
		next := end + len(string(r))
		b, err := c.encode(name[:next])
		if err != nil {
			return "", err
		}
		if len(b) > profile.NameBytes || count >= profile.NameCharacters {
			return name[:end], nil
		}
		end = next
		count++
	}
	return name, nil
}
