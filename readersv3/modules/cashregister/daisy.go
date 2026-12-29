package cashregister

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

func daisyFrame(seq byte, cmd int, data []byte) ([]byte, error) {
	if seq < 32 || cmd < 32 || cmd > 255 || len(data) > 200 {
		return nil, fmt.Errorf("invalid Daisy frame")
	}
	b := append([]byte{1, byte(len(data) + 36), seq, byte(cmd)}, data...)
	b = append(b, 5)
	b = append(b, nibble(checksum(b[1:]))...)
	return append(b, 3), nil
}
func parseDaisyFrame(b []byte, seq byte, cmd int) (response, error) {
	var r response
	if len(b) < 17 || len(b) > 218 || b[0] != 1 || b[len(b)-1] != 3 || int(b[1]) != len(b)-6+32 || b[2] != seq || int(b[3]) != cmd {
		return r, fmt.Errorf("invalid Daisy response envelope")
	}
	end := len(b) - 6
	sep := end - 7
	if b[end] != 5 || b[sep] != 4 {
		return r, fmt.Errorf("invalid Daisy status boundary")
	}
	sum, err := number(b[end+1 : end+5])
	if err != nil || sum != checksum(b[1:end+1]) {
		return r, fmt.Errorf("invalid Daisy checksum")
	}
	r.status = append([]byte(nil), b[sep+1:end]...)
	for _, v := range r.status {
		if v < 128 {
			return r, fmt.Errorf("invalid Daisy status byte")
		}
	}
	r.fields = []string{string(b[4:sep])}
	if r.status[0]&0x37 != 0 || r.status[1]&0x67 != 0 || r.status[2]&5 != 0 || r.status[3]&0x7f != 0 || r.status[4]&0x35 != 0 || r.status[5]&5 != 0 {
		return r, fmt.Errorf("Daisy status error %d (% X)", r.status[3]&127, r.status)
	}
	return r, nil
}
func daisyRaw(r response) (string, error) {
	if len(r.fields) != 1 {
		return "", fmt.Errorf("invalid Daisy payload")
	}
	return r.fields[0], nil
}
func (c *client) daisyRead(ctx context.Context, cmd int, data string) (string, response, error) {
	r, err := c.wireCommand(ctx, cmd, data)
	if err != nil {
		return "", r, err
	}
	s, err := daisyRaw(r)
	return s, r, err
}
func daisyAmount(s string) (int64, error) {
	s = strings.TrimSpace(s)
	if s == "" || !decimal.MatchString(s) {
		return 0, fmt.Errorf("empty Daisy amount")
	}
	if strings.Trim(s, "0.") == "" {
		return 0, nil
	}
	// Do not guess whether undelimited firmware amounts mean lei or bani.
	if !strings.Contains(s, ".") {
		return 0, fmt.Errorf("Daisy amount without decimal point is unsupported: %q", s)
	}
	return scaled(s, 2, 999999999)
}
func (c *client) daisyProbe(ctx context.Context) (Identity, error) {
	out := Identity{Model: "Daisy Compact M (configured)"}
	s, r, err := c.daisyRead(ctx, 90, "")
	if err != nil {
		return out, err
	}
	f := strings.Split(s, ",")
	if len(f) != 5 || strings.TrimSpace(f[3]) != "9" || strings.TrimSpace(f[4]) == "" {
		return out, fmt.Errorf("unsupported Daisy Romanian diagnostics")
	}
	out.Firmware = f[0]
	out.Serial = strings.TrimSpace(f[4])
	out.Status = r.status
	s, _, err = c.daisyRead(ctx, 97, "")
	if err != nil {
		return out, err
	}
	f = strings.Split(s, ",")
	if len(f) != 4 {
		return out, fmt.Errorf("invalid Daisy VAT response")
	}
	for i, v := range f {
		rate, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil || rate < 0 || rate >= 100 {
			return out, fmt.Errorf("invalid Daisy VAT rate")
		}
		out.VAT = append(out.VAT, VAT{i + 1, strings.TrimSpace(v), true})
	}
	out.VAT = append(out.VAT, VAT{5, "0.00", true})
	return out, nil
}

// Command 76 on Compact M RO can return zero-padded 12-digit amounts.
// Interpret this format as bani only for receipt status, never PLU prices.
func daisyStatusAmount(s string) (int64, error) {
	s = strings.TrimSpace(s)
	if len(s) == 12 && !strings.Contains(s, ".") && decimal.MatchString(s) {
		cents, err := strconv.ParseInt(s, 10, 64)
		if err != nil || cents > 999999999 {
			return 0, fmt.Errorf("Daisy receipt amount out of range: %q", s)
		}
		return cents, nil
	}
	return daisyAmount(s)
}

// Command 113 documents FSNo alone. Some RO devices append a second
// counter (e.g. "000002,000000"). Keep the leading document number for
// checkpoint comparisons. Validate both fields before allowing a sale,
// without assigning undocumented fiscal meaning to the second counter.
func daisyDocumentNumber(raw string) (int, error) {
	fields := strings.Split(strings.TrimSpace(raw), ",")
	if len(fields) > 2 {
		return 0, fmt.Errorf("invalid Daisy document number")
	}
	var document int
	for i, field := range fields {
		n, err := strconv.Atoi(field)
		if err != nil || strings.Trim(field, "0123456789") != "" {
			return 0, fmt.Errorf("invalid Daisy document number")
		}
		if i == 0 {
			document = n
		}
	}
	return document, nil
}

func (c *client) daisyFiscalState(ctx context.Context) (FiscalState, error) {
	var out FiscalState
	s, _, err := c.daisyRead(ctx, 76, "T")
	if err != nil {
		return out, err
	}
	f := strings.Split(s, ",")
	// Compact M omits the final field while a sale is open.
	if !(len(f) == 5 || len(f) == 4 && f[0] == "1") || (f[0] != "0" && f[0] != "1") {
		return out, fmt.Errorf("unsupported Daisy receipt status")
	}
	out.Open = f[0] == "1"
	out.Items, err = strconv.Atoi(f[1])
	if err != nil || out.Items < 0 {
		return out, fmt.Errorf("invalid Daisy item count")
	}
	total, err := daisyStatusAmount(f[2])
	if err != nil {
		return out, err
	}
	paid, err := daisyStatusAmount(f[3])
	if err != nil {
		return out, err
	}
	out.Amount = amount(total)
	out.Paid = amount(paid)
	s, _, err = c.daisyRead(ctx, 113, "")
	if err != nil {
		return out, err
	}
	out.Number, err = daisyDocumentNumber(s)
	if err != nil {
		return out, err
	}
	// Command 64 is forbidden during a sale. Command 110 reports
	// the same last Z counter three fields from the end of the daily totals.
	if out.Open {
		daily, _, readErr := c.daisyRead(ctx, 110, "")
		if readErr != nil {
			return out, readErr
		}
		fields := strings.Split(daily, ",")
		if len(fields) != 7 {
			return out, fmt.Errorf("invalid Daisy daily counters")
		}
		out.Z, err = strconv.Atoi(fields[4])
		if err != nil || out.Z < 0 {
			return out, fmt.Errorf("invalid Daisy daily Z number")
		}
		return out, nil
	}
	s, _, err = c.daisyRead(ctx, 64, "")
	if err != nil {
		return out, err
	}
	f = strings.Split(s, ",")
	if len(f) != 7 {
		return out, fmt.Errorf("invalid Daisy fiscal record")
	}
	out.Z, err = strconv.Atoi(f[0])
	if err != nil || out.Z < 0 {
		return out, fmt.Errorf("invalid Daisy fiscal record number")
	}
	return out, nil
}
func receiptTotal(r Receipt) int64 {
	var total int64
	for _, i := range r.Items {
		p, _ := scaled(i.UnitPrice, 2, 999999999)
		q, _ := scaled(i.Quantity, 3, 999999999)
		total += (p*q + 500) / 1000
	}
	return total
}
func receiptItemIndex(cmds []command, next int) int {
	index := -1
	for i := 0; i <= next && i < len(cmds); i++ {
		if cmds[i].code == 49 || cmds[i].code == 58 || cmds[i].code == 138 {
			index++
		}
	}
	return index
}
func daisyDepartment(d Device) int {
	if d.Department == 0 {
		return 1
	}
	return d.Department
}
func daisyTax(group int) string {
	if group == 5 {
		return " "
	}
	if group >= 1 && group <= 4 {
		return string(rune('A' + group - 1))
	}
	return ""
}
func daisyGroup(tax string) (int, error) {
	if tax == " " {
		return 5, nil
	}
	if len(tax) == 1 && tax[0] >= 'A' && tax[0] <= 'D' {
		return int(tax[0]-'A') + 1, nil
	}
	return 0, fmt.Errorf("invalid Daisy tax group")
}
func daisyReceiptCommands(d Device, r Receipt) ([]command, error) {
	// Reuse amount and injection validation, but build native Daisy commands.
	base := d
	base.Type = "datecs-ro"
	base.Model = "dp25-ro-2018"
	validation := r
	validation.Items = append([]Item(nil), r.Items...)
	for i, item := range validation.Items {
		if !validText(item.Unit, 64) {
			return nil, fmt.Errorf("invalid Daisy item unit")
		}
		validation.Items[i].Unit = ""
	}
	if _, err := receiptCommands(base, validation); err != nil {
		return nil, err
	}
	if len(r.Items) > 60 {
		return nil, fmt.Errorf("Daisy supports maximum 60 sales")
	}
	// Buyer lookup (152) and printing (57) use the exact same key.
	// Validate the numeric portion only, preserving RO on both commands.
	digits := strings.TrimPrefix(r.FiscalCode, "RO")
	if r.FiscalCode != "" && digits == "" {
		return nil, fmt.Errorf("missing Daisy buyer CIF digits")
	}
	for _, v := range digits {
		if v < '0' || v > '9' {
			return nil, fmt.Errorf("Daisy buyer CIF must contain digits")
		}
	}
	if len(r.FiscalCode) > 13 {
		return nil, fmt.Errorf("Daisy buyer CIF too long")
	}
	cmds := []command{{48, fmt.Sprintf("%d,%s,1", d.Operator, d.Password)}}
	if r.FiscalCode != "" {
		cmds = append(cmds, command{57, r.FiscalCode})
	}
	for _, text := range r.Comments {
		c := client{encoding: d.Encoding}
		b, err := c.encode(text)
		if err != nil || len(b) > 32 {
			return nil, fmt.Errorf("Daisy comment exceeds model limit")
		}
		cmds = append(cmds, command{54, text})
	}
	for _, item := range r.Items {
		q, err := scaled(item.Quantity, 3, 99999999)
		if err != nil {
			return nil, err
		}
		qty := fmt.Sprintf("%d.%03d", q/1000, q%1000)
		if item.PLU != "" {
			code, err := pluCode(item.PLU)
			if err != nil || code > 30000 {
				return nil, fmt.Errorf("Daisy PLU must be 1..30000")
			}
			sale := fmt.Sprintf("%d*%s", code, qty)
			if item.CatalogPrice != "" {
				sale += "@" + item.UnitPrice
			}
			cmds = append(cmds, command{58, sale})
		} else {
			group := item.VATGroup
			if group == 0 {
				group = d.VATGroup
			}
			if group != d.VATGroup {
				return nil, fmt.Errorf("Daisy free-text items must use the configured department VAT group")
			}
			name, err := itemName(d, item.Name)
			if err != nil {
				return nil, err
			}
			cmds = append(cmds, command{54, name}, command{138, fmt.Sprintf("%d*%s@%s", daisyDepartment(d), qty, item.UnitPrice)})
		}
	}
	// Command 53 with only TAB settles the exact outstanding amount
	// in cash. Numbered payment slots are not portable across registers.
	payment := "\t"
	if r.Payment == "card" {
		payment += "1," + amount(receiptTotal(r))
	}
	cmds = append(cmds, command{53, payment}, command{56, ""})
	c := client{encoding: d.Encoding}
	for _, cmd := range cmds {
		b, err := c.encode(cmd.data)
		if err != nil {
			return nil, err
		}
		if _, err = daisyFrame(32, cmd.code, b); err != nil {
			return nil, err
		}
	}
	return cmds, nil
}
func daisyPreflight(ctx context.Context, d Device, c *client, r Receipt) error {
	if d.Type != "daisy-ro" {
		return nil
	}
	// A passwordless profile is useful for catalogue reads, but command
	// 48 requires operator credentials. Fail before any fiscal write.
	if d.Password == "" {
		return fmt.Errorf("Configurează parola operatorului Daisy %d înainte de emiterea bonului", d.Operator)
	}
	state, err := c.fiscalState(ctx)
	if err != nil {
		return err
	}
	if state.Open {
		return fmt.Errorf("Daisy receipt already open")
	}
	if d.Mode != "cash-register" {
		_, group, unit, err := c.daisyDepartmentInfo(ctx, daisyDepartment(d))
		if err != nil {
			return err
		}
		for _, item := range r.Items {
			if _, err = validateDaisyUnit(ctx, c.command, unit, item); err != nil {
				return err
			}
		}
		if group != d.VATGroup {
			return fmt.Errorf("Daisy department VAT differs from selected VAT group; configure the department on the register")
		}
	}
	return nil
}

// ensureDaisyBuyer runs under the device lock before opening the receipt.
// Command 152 P also replaces an existing buyer's name and address. Only
// an explicit F from the lookup permits a write. Never replay a failed
// write here: a later retry starts by reading the register again.
func (c *client) ensureDaisyBuyer(ctx context.Context, cui string) error {
	data, _, err := c.daisyRead(ctx, 152, "R"+cui)
	if err != nil {
		return fmt.Errorf("Citire cumpărător Daisy: %w", err)
	}
	if data == "F" {
		ack, _, err := c.daisyRead(ctx, 152, "P"+cui)
		if err != nil {
			return fmt.Errorf("Înregistrare CUI Daisy: %w", err)
		}
		if ack != "P" {
			return fmt.Errorf("Casa Daisy nu a confirmat înregistrarea CUI-ului")
		}
		data, _, err = c.daisyRead(ctx, 152, "R"+cui)
		if err != nil {
			return fmt.Errorf("Verificare CUI Daisy: %w", err)
		}
	}
	// A CIF-only entry has two empty tab-separated fields. The key must
	// exactly match the value that command 57 will print, including RO.
	fields := strings.Split(data, "\t")
	if len(fields) != 3 || fields[0] != cui {
		return fmt.Errorf("Casa Daisy nu a confirmat CUI-ul solicitat")
	}
	return nil
}

func (c *client) daisyDepartmentInfo(ctx context.Context, id int) (string, int, int, error) {
	s, _, err := c.daisyRead(ctx, 131, "R"+strconv.Itoa(id))
	if err != nil {
		return "", 0, 0, err
	}
	d, err := parseDaisyDepartment(s, id)
	return d.Name, d.VATGroup, d.Unit, err
}

func validateDaisyUnit(ctx context.Context, call pluCommand, unit int, item Item) (string, error) {
	r, err := call(ctx, 196, "R"+strconv.Itoa(unit))
	if err != nil {
		return "", err
	}
	raw, err := daisyRaw(r)
	if err != nil {
		return "", err
	}
	f := strings.Split(raw, "\t")
	if len(f) != 2 || !validText(f[0], 64) {
		return "", fmt.Errorf("invalid Daisy unit response")
	}
	digits, err := strconv.Atoi(f[1])
	if err != nil || digits < 0 || digits > 3 {
		return "", fmt.Errorf("unsupported Daisy unit precision")
	}
	// Compact M returns P,01,buc while older devices return just buc.
	// Compare the label after checking that the echoed unit is the requested one.
	label := f[0]
	if strings.HasPrefix(label, "P,") {
		parts := strings.SplitN(label, ",", 3)
		id, parseErr := strconv.Atoi(parts[1])
		if len(parts) != 3 || parseErr != nil || id != unit || strings.TrimSpace(parts[2]) == "" {
			return "", fmt.Errorf("invalid Daisy unit identity")
		}
		label = parts[2]
	}
	if item.Unit != "" && !strings.EqualFold(strings.TrimSpace(item.Unit), strings.TrimSpace(label)) {
		return "", fmt.Errorf("item unit does not match the Daisy department unit")
	}
	quantity := item.Quantity
	if quantity == "" {
		quantity = "1.000"
	}
	q, err := scaled(quantity, 3, 99999999)
	if err != nil {
		return "", err
	}
	factor := int64(1)
	for n := digits; n < 3; n++ {
		factor *= 10
	}
	if q%factor != 0 {
		return "", fmt.Errorf("quantity exceeds precision configured for Daisy unit")
	}
	return label, nil
}
