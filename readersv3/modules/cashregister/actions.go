package cashregister

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

func (e *Engine) Get(owner, id string) (Operation, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.closed {
		return Operation{}, errors.New("service stopped")
	}
	o, _, err := e.operation(owner, id)
	return o, err
}
func (e *Engine) Reserve(owner string, r Receipt) (Operation, bool, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	e.reservationMu.Lock()
	defer e.reservationMu.Unlock()
	var o Operation
	if e.closed {
		return o, false, errors.New("service stopped")
	}
	raw, _ := json.Marshal(r)
	sum := sha256.Sum256(raw)
	hash := hex.EncodeToString(sum[:])
	existing, h, err := e.operation(owner, r.OperationID)
	if err == nil {
		if hash != h {
			return o, false, errors.New("operation_id already used with different content")
		}
		return existing, false, nil
	}
	if err != sql.ErrNoRows {
		return o, false, err
	}
	d := e.devices[r.DeviceID]
	if d == nil || !d.config.Enabled || d.finding {
		return o, false, errors.New("cash register unavailable")
	}
	if err = validateReceiptInput(d.config, r); err != nil {
		return o, false, err
	}
	var count int
	if err = e.db.QueryRow(`SELECT count(*) FROM cash_operations WHERE device=? AND state IN ('queued','sending','unknown','recovering','cancelling')`, r.DeviceID).Scan(&count); err != nil {
		return o, false, err
	}
	if count > 0 {
		return o, false, errors.New("cash register busy or receipt requires recovery")
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	cp, _ := json.Marshal(checkpoint{Receipt: r, Device: d.config})
	_, err = e.db.Exec(`INSERT INTO cash_operations(owner,id,device,hash,state,created,updated,checkpoint) VALUES(?,?,?,?,'queued',?,?,?)`, owner, r.OperationID, r.DeviceID, hash, now, now, string(cp))
	if err != nil {
		return o, false, err
	}
	return Operation{Owner: owner, ID: r.OperationID, DeviceID: r.DeviceID, State: "queued", Created: now, Updated: now}, true, nil
}
func (e *Engine) MarkNotSent(owner, id string, err error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if !e.closed {
		_, _ = e.db.Exec(`UPDATE cash_operations SET state='not_sent',error=?,updated=? WHERE owner=? AND id=? AND state='queued'`, err.Error(), time.Now().UTC().Format(time.RFC3339Nano), owner, id)
	}
}
func (e *Engine) BeginAction(owner, id, action string) (Operation, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	e.reservationMu.Lock()
	defer e.reservationMu.Unlock()
	if e.closed {
		return Operation{}, errors.New("service stopped")
	}
	o, _, err := e.operation(owner, id)
	if err != nil {
		return o, err
	}
	if o.State == "completed" {
		if action == "cancel" {
			return o, errors.New("closed fiscal receipt cannot be cancelled")
		}
		return o, nil
	}
	if o.State == "cancelled" {
		return o, nil
	}
	if o.State != "unknown" && o.State != "not_sent" {
		return o, errors.New("operation is busy or not recoverable")
	}
	if o.State == "not_sent" && action == "cancel" {
		o.State = "cancelled"
		return e.finish(owner, o)
	}
	next := "recovering"
	if action == "cancel" {
		next = "cancelling"
	}
	if o.State == "not_sent" {
		next = "retrying"
	}
	_, err = e.db.Exec(`UPDATE cash_operations SET state=?,updated=? WHERE owner=? AND id=?`, next, time.Now().UTC().Format(time.RFC3339Nano), owner, id)
	o.State = next
	return o, err
}
func (e *Engine) ActionFailed(owner, id string, err error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if !e.closed {
		_, _ = e.db.Exec(`UPDATE cash_operations SET state=CASE WHEN state='retrying' THEN 'not_sent' ELSE 'unknown' END,error=?,updated=? WHERE owner=? AND id=? AND state IN ('retrying','recovering','cancelling')`, err.Error(), time.Now().UTC().Format(time.RFC3339Nano), owner, id)
	}
}
func (e *Engine) FiscalStatus(ctx context.Context, id string) (FiscalState, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	d := e.devices[id]
	if e.closed || d == nil {
		return FiscalState{}, errors.New("device unavailable")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.connect(e.open); err != nil {
		return FiscalState{}, err
	}
	s, err := d.client.fiscalState(ctx)
	if err != nil {
		d.fail(err)
	}
	return s, err
}
func (e *Engine) Test(ctx context.Context, cfg Device) (Identity, error) {
	cfg.Enabled = true
	if err := validateDevices([]Device{cfg}); err != nil {
		return Identity{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return Identity{}, errors.New("service stopped")
	}
	for port := range e.findPorts {
		if samePort(port, cfg.Port) {
			return Identity{}, errors.New("serial discovery in progress")
		}
	}
	// The exclusive engine lock also keeps live receipts from sharing this port.
	for _, d := range e.devices {
		if samePort(d.config.Port, cfg.Port) && d.client != nil {
			d.client.port.Close()
			d.client = nil
		}
	}
	c, err := e.open(cfg)
	if err != nil {
		return Identity{}, err
	}
	c.daisy = cfg.Type == "daisy-ro"
	defer c.port.Close()
	return c.probe(ctx)
}
func (e *Engine) Cancel(ctx context.Context, owner, id string) (Operation, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	o, _, err := e.operation(owner, id)
	if err != nil {
		return o, err
	}
	if o.State != "cancelling" {
		return o, errors.New("cancellation not requested")
	}
	d := e.devices[o.DeviceID]
	if d == nil {
		return o, errors.New("device unavailable")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	var raw string
	if err = e.db.QueryRow(`SELECT checkpoint FROM cash_operations WHERE owner=? AND id=?`, owner, id).Scan(&raw); err != nil {
		return o, err
	}
	var cp checkpoint
	if err = json.Unmarshal([]byte(raw), &cp); err != nil {
		return o, err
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
		return o, errors.New("device serial differs from receipt")
	}
	now, err := d.client.fiscalState(ctx)
	if err != nil {
		d.fail(err)
		return o, err
	}
	paid, _ := money(now.Paid)
	if !now.Open {
		return o, errors.New("receipt is closed; cancellation is not allowed")
	}
	if paid != 0 {
		return o, errors.New("receipt has payments; cancellation refused")
	}
	// Never cancel an unrelated manually opened receipt.
	knownOpenAck := cp.Next == 1 && !cp.Pending && now.Items == 0 && now.Amount == "0.00" && now.Number == cp.Before.Number+1 && now.Z == cp.Before.Z
	if !knownOpenAck && (cp.Next == 0 || now.Number != cp.Before.Number || now.Z != cp.Before.Z || now.FiscalNumber != cp.Before.FiscalNumber) {
		return o, errors.New("cannot establish that this open receipt belongs to the operation")
	}
	cp.CancelPending = true
	if err = e.saveCheckpoint(owner, id, cp); err != nil {
		return o, err
	}
	cancelCommand := 60
	if d.config.Type == "daisy-ro" {
		cancelCommand = 130
	}
	if _, err = d.client.command(ctx, cancelCommand, ""); err != nil {
		return e.uncertain(owner, d, o, err)
	}
	now, err = d.client.fiscalState(ctx)
	if err != nil {
		return e.uncertain(owner, d, o, err)
	}
	if now.Open {
		return e.uncertain(owner, d, o, fmt.Errorf("device still reports an open receipt"))
	}
	o.State = "cancelled"
	o.Error = ""
	o.Fiscal = &now
	return e.finish(owner, o)
}
