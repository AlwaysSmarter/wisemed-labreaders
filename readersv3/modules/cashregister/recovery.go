package cashregister

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Fiscal numbers are always read from command 76, never assigned by the utility.
type FiscalState struct {
	Open         bool   `json:"open"`
	Number       int    `json:"number"`
	Z            int    `json:"z"`
	FiscalNumber int    `json:"fiscal_number"`
	Items        int    `json:"items"`
	Amount       string `json:"amount"`
	Paid         string `json:"paid"`
}

func (c *client) fiscalState(ctx context.Context) (FiscalState, error) {
	if c.daisy {
		return c.daisyFiscalState(ctx)
	}
	var s FiscalState
	r, err := c.command(ctx, 76, "")
	if err != nil {
		return s, err
	}
	if len(r.fields) != 8 {
		return s, errors.New("unsupported Romanian receipt status response")
	}
	if r.fields[1] != "0" && r.fields[1] != "1" {
		return s, errors.New("invalid receipt open flag")
	}
	s.Open = r.fields[1] == "1"
	values := []*int{&s.Number, &s.Z, &s.FiscalNumber, &s.Items}
	for i, p := range values {
		n, e := strconv.Atoi(r.fields[i+2])
		if e != nil || n < 0 {
			return s, errors.New("invalid fiscal counter")
		}
		*p = n
	}
	s.Amount = r.fields[6]
	s.Paid = r.fields[7]
	if _, err = money(s.Amount); err != nil {
		return s, err
	}
	if _, err = money(s.Paid); err != nil {
		return s, err
	}
	return s, nil
}
func money(s string) (int64, error) {
	if s == "0" || s == "0.00" {
		return 0, nil
	}
	return scaled(s, 2, 999999999)
}

type checkpoint struct {
	DaisyFiscal   int         `json:"daisy_fiscal,omitempty"`
	CancelPending bool        `json:"cancel_pending"`
	Receipt       Receipt     `json:"receipt"`
	Device        Device      `json:"device"`
	Serial        string      `json:"serial"`
	Next          int         `json:"next"`
	Pending       bool        `json:"pending"`
	Before        FiscalState `json:"before"`
}

func (e *Engine) saveCheckpoint(owner, id string, cp checkpoint) error {
	b, err := json.Marshal(cp)
	if err != nil {
		return err
	}
	_, err = e.db.Exec(`UPDATE cash_operations SET checkpoint=? WHERE owner=? AND id=?`, string(b), owner, id)
	return err
}
func (e *Engine) execute(ctx context.Context, owner string, d *deviceState, cp checkpoint, result Operation) (Operation, error) {
	cmds, err := receiptCommands(cp.Device, cp.Receipt)
	if err != nil {
		return result, err
	}
	for cp.Next < len(cmds) {
		before, err := d.client.fiscalState(ctx)
		if err != nil {
			return e.uncertain(owner, d, result, err)
		}
		cmd := cmds[cp.Next]
		if cmd.code == 48 && before.Open {
			return e.uncertain(owner, d, result, errors.New("a receipt is already open"))
		}
		if cp.Next > 0 && !before.Open {
			return e.uncertain(owner, d, result, errors.New("expected receipt is no longer open"))
		}
		if cp.Next > 1 && (before.Number != cp.Before.Number || before.Z != cp.Before.Z || before.FiscalNumber != cp.Before.FiscalNumber) {
			return e.uncertain(owner, d, result, errors.New("receipt identity changed"))
		}
		// Compact M refuses unit queries while a receipt is open. Recheck
		// department VAT and all item quantities before command 48, including
		// when resuming an opening that demonstrably did not execute.
		if cmd.code == 48 && cp.Device.Type == "daisy-ro" && cp.Device.Mode != "cash-register" {
			if err := daisyPreflight(ctx, cp.Device, d.client, cp.Receipt); err != nil {
				return e.uncertain(owner, d, result, err)
			}
		}
		// Daisy refuses catalogue and unit queries during a fiscal sale.
		// Verify all resolved PLUs immediately before opening, including
		// replay of an unexecuted open. Payment still requires the exact total.
		if cmd.code == 48 && cp.Device.Type == "daisy-ro" && cp.Device.Mode == "cash-register" {
			for _, item := range cp.Receipt.Items {
				if err := verifyPLUItem(ctx, cp.Device, d.client.command, item); err != nil {
					return e.uncertain(owner, d, result, err)
				}
			}
		}
		// Both receipt modes reach this point after validating the sale.
		// Buyer registration is durable on the device, independent of the
		// receipt. A failure here precedes 48, so no fiscal sale was sent.
		if cmd.code == 48 && cp.Device.Type == "daisy-ro" && cp.Receipt.FiscalCode != "" {
			if err := d.client.ensureDaisyBuyer(ctx, cp.Receipt.FiscalCode); err != nil {
				d.fail(err)
				result.State = "not_sent"
				result.Error = err.Error()
				return e.finish(owner, result)
			}
		}
		if cmd.code == 58 && cp.Device.Type != "daisy-ro" {
			index := receiptItemIndex(cmds, cp.Next)
			if index < 0 || index >= len(cp.Receipt.Items) {
				return e.uncertain(owner, d, result, errors.New("invalid PLU checkpoint"))
			}
			if err := verifyPLUItem(ctx, cp.Device, d.client.command, cp.Receipt.Items[index]); err != nil {
				return e.uncertain(owner, d, result, err)
			}
		}
		if cmd.code == 53 {
			expected := receiptTotal(cp.Receipt)
			actual, _ := money(before.Amount)
			paid, _ := money(before.Paid)
			if expected != actual || paid != 0 {
				return e.uncertain(owner, d, result, errors.New("device total or payment differs from receipt; no payment sent"))
			}
		}
		cp.Before = before
		cp.Pending = true
		if err = e.saveCheckpoint(owner, result.ID, cp); err != nil {
			return e.uncertain(owner, d, result, err)
		}
		reply, commandErr := d.client.command(ctx, cmd.code, cmd.data)
		if commandErr != nil {
			err = commandErr
			return e.uncertain(owner, d, result, err)
		}
		if cp.Device.Type == "daisy-ro" && cmd.code == 56 {
			parts := strings.Split(reply.fields[0], ",")
			cp.DaisyFiscal, _ = strconv.Atoi(parts[1])
		}
		cp.Next++
		cp.Pending = false
		if err = e.saveCheckpoint(owner, result.ID, cp); err != nil {
			return e.uncertain(owner, d, result, err)
		}
	}
	state, err := d.client.fiscalState(ctx)
	if err != nil {
		return e.uncertain(owner, d, result, err)
	}
	if state.Open {
		return e.uncertain(owner, d, result, errors.New("receipt still open after close command"))
	}
	result.State = "completed"
	result.Error = ""
	if cp.Device.Type == "daisy-ro" {
		state.FiscalNumber = cp.DaisyFiscal
	}
	result.Fiscal = &state
	return e.finish(owner, result)
}
func (e *Engine) uncertain(owner string, d *deviceState, r Operation, err error) (Operation, error) {
	r.State = "unknown"
	r.Error = err.Error()
	d.fail(err)
	return e.finish(owner, r)
}
func (e *Engine) finish(owner string, r Operation) (Operation, error) {
	r.Updated = time.Now().UTC().Format(time.RFC3339Nano)
	b, _ := json.Marshal(r.Fiscal)
	_, err := e.db.Exec(`UPDATE cash_operations SET state=?,error=?,updated=?,fiscal=? WHERE owner=? AND id=?`, r.State, r.Error, r.Updated, string(b), owner, r.ID)
	return r, err
}

// recoveryStep only infers execution when the fiscal receipt's identity and
// observable counters unambiguously match this one command. Text is not inferable.
func recoveryStep(cp checkpoint, now FiscalState) (bool, error) {
	cmds, err := receiptCommands(cp.Device, cp.Receipt)
	if err != nil {
		return false, err
	}
	if cp.Next >= len(cmds) {
		return true, nil
	}
	before := cp.Before
	cmd := cmds[cp.Next]
	same := now.Number == before.Number && now.Z == before.Z && now.FiscalNumber == before.FiscalNumber
	a, _ := money(now.Amount)
	b, _ := money(before.Amount)
	p, _ := money(now.Paid)
	q, _ := money(before.Paid)
	unchanged := same && now.Open == before.Open && now.Items == before.Items && a == b && p == q
	switch cmd.code {
	case 48:
		if unchanged && !now.Open {
			return false, nil
		}
	case 49, 58, 138:
		if same && now.Open && before.Open {
			if unchanged {
				return false, nil
			}
			index := receiptItemIndex(cmds, cp.Next)
			if index >= 0 && index < len(cp.Receipt.Items) {
				i := cp.Receipt.Items[index]
				price, _ := scaled(i.UnitPrice, 2, 999999999)
				quantity, _ := scaled(i.Quantity, 3, 999999999)
				if now.Items == before.Items+1 && a == b+(price*quantity+500)/1000 && p == q {
					return true, nil
				}
			}
		}
	case 53:
		if same && now.Open && before.Open && now.Items == before.Items && a == b {
			if p == q {
				return false, nil
			}
			if p == a && q == 0 {
				return true, nil
			}
		}
	case 56:
		if cp.Device.Type == "daisy-ro" && !now.Open {
			return false, errors.New("Daisy close confirmation lost; verify final receipt on device, no reprint sent")
		}
		if same && now.Items == before.Items && a == b && p == q {
			if !now.Open && before.Open {
				return true, nil
			}
			if unchanged && now.Open {
				return false, nil
			}
		}
	}
	return false, errors.New("cannot establish execution of pending command safely; inspect receipt on device (no new receipt sent)")
}
func (e *Engine) Recover(ctx context.Context, owner, id string) (Operation, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	var empty Operation
	if e.closed {
		return empty, errors.New("service stopped")
	}
	o, _, err := e.operation(owner, id)
	if err != nil {
		return empty, err
	}
	d := e.devices[o.DeviceID]
	if d == nil {
		return o, errors.New("restore cash register configuration first")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	o, _, err = e.operation(owner, id)
	if err != nil {
		return o, err
	}
	if o.State == "completed" {
		return o, nil
	}
	if o.State != "unknown" && o.State != "recovering" && o.State != "retrying" {
		return o, errors.New("operation is not awaiting recovery")
	}
	var raw string
	if err = e.db.QueryRow(`SELECT checkpoint FROM cash_operations WHERE owner=? AND id=?`, owner, id).Scan(&raw); err != nil {
		return o, err
	}
	var cp checkpoint
	if err = json.Unmarshal([]byte(raw), &cp); err != nil {
		return o, errors.New("missing durable recovery checkpoint")
	}
	if cp.CancelPending {
		return o, errors.New("cancellation outcome uncertain; retry cancellation or verify device, do not resume sale")
	}
	// A rejected Daisy opening can be recovered after filling an empty
	// operator password. Only that field may differ. The serial check and
	// recoveryStep must still prove that no receipt opened before replay.
	if cp.Device.Type == "daisy-ro" && cp.Next == 0 && cp.Pending && !cp.Before.Open && cp.Serial != "" && cp.Device.Password == "" && o.State != "retrying" {
		if d.config.Password == "" {
			return o, errors.New("Configurează parola operatorului Daisy înainte de recuperarea bonului")
		}
		cp.Device.Password = d.config.Password
	}
	if cp.Device != d.config {
		return o, errors.New("restore original settings before recovery")
	}
	if o.State == "retrying" {
		// No fiscal command was sent in the earlier attempt.
		if err = d.connect(e.open); err != nil {
			return o, err
		}
		identity, err := d.client.probe(ctx)
		if err != nil {
			d.fail(err)
			return o, err
		}
		if identity.Status[2]&0x28 != 0 {
			return o, errors.New("device has an open receipt")
		}
		if err = daisyPreflight(ctx, cp.Device, d.client, cp.Receipt); err != nil {
			return o, err
		}
		cp.Receipt, err = resolvePLUReceipt(ctx, cp.Device, d.client.command, cp.Receipt)
		if err != nil {
			return o, err
		}
		for _, item := range cp.Receipt.Items {
			group := item.VATGroup
			if group == 0 {
				group = cp.Device.VATGroup
			}
			if group < 1 || group > len(identity.VAT) || !identity.VAT[group-1].Enabled {
				return o, fmt.Errorf("VAT group %d disabled", group)
			}
		}
		cp.Serial = identity.Serial
		if err = e.saveCheckpoint(owner, id, cp); err != nil {
			return o, err
		}
		if _, err = e.db.Exec(`UPDATE cash_operations SET state='sending' WHERE owner=? AND id=?`, owner, id); err != nil {
			return o, err
		}
		return e.execute(ctx, owner, d, cp, o)
	}
	if cp.Device != d.config {
		return o, errors.New("restore original device settings before recovery")
	}
	if err = d.connect(e.open); err != nil {
		return o, err
	}
	identity, err := d.client.probe(ctx)
	if err != nil {
		d.fail(err)
		return o, err
	}
	if identity.Serial == "" || identity.Serial != cp.Serial {
		return o, errors.New("connected device does not match the receipt's serial")
	}
	now, err := d.client.fiscalState(ctx)
	if err != nil {
		d.fail(err)
		return o, err
	}
	cmds, err := receiptCommands(cp.Device, cp.Receipt)
	if err != nil {
		return o, err
	}
	if cp.Pending {
		executed, err := recoveryStep(cp, now)
		if err != nil {
			return o, err
		}
		if executed {
			cp.Next++
		}
		cp.Pending = false
	} else if cp.Next < len(cmds) {
		// Completed commands may have been followed by manual operations during downtime.
		// Compare to expected counters, refusing a different receipt.
		if cp.Next > 1 && (now.Number != cp.Before.Number || now.Z != cp.Before.Z || now.FiscalNumber != cp.Before.FiscalNumber) {
			return o, errors.New("receipt identity changed; recovery stopped")
		}
		previous := cp
		previous.Next--
		previous.Pending = true
		// Daisy 113 counts issued documents; the acknowledged empty
		// receipt has not advanced that counter yet. Require the same Z.
		expectedNumber := cp.Before.Number + 1
		if cp.Device.Type == "daisy-ro" {
			expectedNumber = cp.Before.Number
		}
		if cp.Next == 1 && now.Open && now.Items == 0 && now.Amount == "0.00" && now.Paid == "0.00" && now.Number == expectedNumber && now.Z == cp.Before.Z {
			cp.Before = now
		} else if cp.Next > 0 {
			ok, err := recoveryStep(previous, now)
			if err != nil || !ok {
				// Acknowledged free text has no counters; require an unchanged open receipt.
				if cmds[cp.Next-1].code != 54 || now != cp.Before || !now.Open {
					return o, fmt.Errorf("device state no longer matches acknowledged command")
				}
			}
		}
	}
	if cp.Next >= len(cmds) {
		if now.Open || now.Number != cp.Before.Number || now.Z != cp.Before.Z {
			return o, errors.New("closed receipt identity not confirmed")
		}
		o.Fiscal = &now
		o.State = "completed"
		o.Error = ""
		return e.finish(owner, o)
	}
	if err = e.saveCheckpoint(owner, id, cp); err != nil {
		return o, err
	}
	if _, err = e.db.Exec(`UPDATE cash_operations SET state='sending',error='' WHERE owner=? AND id=?`, owner, id); err != nil {
		return o, err
	}
	return e.execute(ctx, owner, d, cp, o)
}
