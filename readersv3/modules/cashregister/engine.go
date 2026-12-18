package cashregister

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gofrs/flock"
	_ "modernc.org/sqlite"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

type deviceState struct {
	finding   bool
	mu        sync.Mutex
	config    Device
	client    *client
	identity  Identity
	lastError string
}
type DeviceStatus struct {
	Device    Device   `json:"device"`
	Connected bool     `json:"connected"`
	Identity  Identity `json:"identity"`
	Error     string   `json:"error,omitempty"`
}
type Operation struct {
	Owner    string       `json:"owner"`
	ID       string       `json:"operation_id"`
	DeviceID string       `json:"device_id"`
	State    string       `json:"state"`
	Error    string       `json:"error,omitempty"`
	Created  string       `json:"created"`
	Updated  string       `json:"updated"`
	Fiscal   *FiscalState `json:"fiscal,omitempty"`
}
type Engine struct {
	findPorts     map[string]bool
	reservationMu sync.Mutex
	mu            sync.RWMutex
	devices       map[string]*deviceState
	db            *sql.DB
	lock          *flock.Flock
	open          func(Device) (*client, error)
	closed        bool
}

func Open(path string, ds []Device) (*Engine, error) {
	if e := validateDevices(ds); e != nil {
		return nil, e
	}
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return nil, e
	}
	lock := flock.New(path + ".lock")
	ok, e := lock.TryLock()
	if e != nil {
		return nil, fmt.Errorf("cannot lock cash register database %q: %w", path, e)
	}
	if !ok {
		return nil, fmt.Errorf("cash register database %q is already in use by another application instance; stop the existing service or process before starting another instance", path)
	}
	file, e := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		lock.Unlock()
		return nil, e
	}
	file.Close()
	if e = os.Chmod(path, 0600); e != nil {
		lock.Unlock()
		return nil, e
	}
	db, e := sql.Open("sqlite", path)
	if e != nil {
		lock.Unlock()
		return nil, e
	}
	db.SetMaxOpenConns(1)
	_, e = db.Exec(`PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL; PRAGMA busy_timeout=5000;
 CREATE TABLE IF NOT EXISTS cash_operations (owner TEXT NOT NULL, id TEXT NOT NULL, device TEXT NOT NULL, hash TEXT NOT NULL, state TEXT NOT NULL, error TEXT NOT NULL DEFAULT '', created TEXT NOT NULL, updated TEXT NOT NULL, checkpoint TEXT NOT NULL DEFAULT '', fiscal TEXT NOT NULL DEFAULT 'null', PRIMARY KEY(owner,id));
 UPDATE cash_operations SET state='unknown', error='Application stopped during receipt; verify on device before continuing' WHERE state IN ('sending','recovering','cancelling'); UPDATE cash_operations SET state='not_sent' WHERE state IN ('queued','retrying');`)
	if e != nil {
		db.Close()
		lock.Unlock()
		return nil, e
	}
	out := &Engine{devices: map[string]*deviceState{}, db: db, lock: lock, open: openClient}
	for _, d := range ds {
		out.devices[d.ID] = &deviceState{config: d}
	}
	return out, nil
}
func (e *Engine) Close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	e.closed = true
	for _, d := range e.devices {
		d.mu.Lock()
		if d.client != nil {
			d.client.port.Close()
			d.client = nil
		}
		d.mu.Unlock()
	}
	e.db.Close()
	e.lock.Unlock()
}
func (e *Engine) Configure(ds []Device, save func() error) error {
	if err := validateDevices(ds); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return errors.New("service stopped")
	}
	if len(e.findPorts) > 0 {
		return errors.New("stop serial discovery before changing configuration")
	}
	for id, old := range e.devices {
		unchanged := false
		for _, d := range ds {
			if d.ID == id && d == old.config {
				unchanged = true
			}
		}
		if !unchanged {
			var n int
			if err := e.db.QueryRow(`SELECT count(*) FROM cash_operations WHERE device=? AND state IN ('queued','sending','unknown','recovering','cancelling','retrying')`, id).Scan(&n); err != nil {
				return err
			}
			if n > 0 {
				return errors.New("resolve pending receipts before changing device settings")
			}
		}
	}
	if err := save(); err != nil {
		return err
	}
	next := map[string]*deviceState{}
	for _, d := range ds {
		if old := e.devices[d.ID]; old != nil && old.config == d {
			next[d.ID] = old
		} else {
			next[d.ID] = &deviceState{config: d}
		}
	}
	for id, d := range e.devices {
		if next[id] != d && d.client != nil {
			d.client.port.Close()
		}
	}
	e.devices = next
	return nil
}
func (d *deviceState) connect(open func(Device) (*client, error)) error {
	if d.finding {
		return errors.New("serial port discovery in progress")
	}
	if !d.config.Enabled {
		return errors.New("device disabled")
	}
	if d.client == nil {
		c, err := open(d.config)
		if err != nil {
			d.lastError = err.Error()
			return err
		}
		c.daisy = d.config.Type == "daisy-ro"
		d.client = c
	}
	return nil
}
func (d *deviceState) fail(err error) {
	d.lastError = err.Error()
	if d.client != nil {
		d.client.port.Close()
		d.client = nil
	}
}
func (e *Engine) Probe(ctx context.Context, id string) (Identity, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	d := e.devices[id]
	if e.closed || d == nil {
		return Identity{}, errors.New("device unavailable")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.connect(e.open); err != nil {
		return Identity{}, err
	}
	out, err := d.client.probe(ctx)
	d.identity = out
	if err != nil {
		d.fail(err)
		return out, err
	}
	d.lastError = ""
	return out, nil
}
func (e *Engine) Run(ctx context.Context) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		e.mu.RLock()
		ids := []string{}
		for id, d := range e.devices {
			d.mu.Lock()
			if d.config.Enabled && d.client == nil {
				ids = append(ids, id)
			}
			d.mu.Unlock()
		}
		e.mu.RUnlock()
		var wg sync.WaitGroup
		for _, id := range ids {
			wg.Add(1)
			go func(id string) { defer wg.Done(); _, _ = e.Probe(ctx, id) }(id)
		}
		wg.Wait()
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
func (e *Engine) Status() []DeviceStatus {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := []DeviceStatus{}
	for _, d := range e.devices {
		if !d.mu.TryLock() {
			cfg := d.config
			cfg.Password = ""
			out = append(out, DeviceStatus{Device: cfg, Error: "Operație în curs"})
			continue
		}
		cfg := d.config
		cfg.Password = ""
		out = append(out, DeviceStatus{cfg, d.client != nil, d.identity, d.lastError})
		d.mu.Unlock()
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Device.Name < out[j].Device.Name })
	return out
}
func (e *Engine) Configs() []Device {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := []Device{}
	for _, d := range e.devices {
		out = append(out, d.config)
	}
	return out
}
func (e *Engine) operation(owner, id string) (Operation, string, error) {
	var o Operation
	o.Owner = owner
	var hash, fiscal string
	err := e.db.QueryRow(`SELECT id,device,state,error,created,updated,hash,fiscal FROM cash_operations WHERE owner=? AND id=?`, owner, id).Scan(&o.ID, &o.DeviceID, &o.State, &o.Error, &o.Created, &o.Updated, &hash, &fiscal)
	if err == nil {
		_ = json.Unmarshal([]byte(fiscal), &o.Fiscal)
	}
	return o, hash, err
}
func (e *Engine) History(owner string, admin bool) ([]Operation, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.closed {
		return nil, errors.New("service stopped")
	}
	rows, err := e.db.Query(`SELECT owner,id,device,state,error,created,updated,fiscal FROM cash_operations WHERE owner=? OR ? ORDER BY created DESC LIMIT 100`, owner, admin)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Operation{}
	for rows.Next() {
		var o Operation
		var fiscal string
		if err = rows.Scan(&o.Owner, &o.ID, &o.DeviceID, &o.State, &o.Error, &o.Created, &o.Updated, &fiscal); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(fiscal), &o.Fiscal)
		out = append(out, o)
	}
	return out, rows.Err()
}
func (e *Engine) Print(ctx context.Context, owner string, r Receipt) (Operation, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	var empty Operation
	if e.closed {
		return empty, errors.New("service stopped")
	}
	// Idempotency hashes describe caller intent, independently of later configuration changes.
	raw, _ := json.Marshal(r)
	sum := sha256.Sum256(raw)
	hash := hex.EncodeToString(sum[:])
	existing, h, err := e.operation(owner, r.OperationID)
	if err == nil {
		if h != hash {
			return empty, errors.New("operation_id already used with different content")
		}
		if existing.State != "queued" {
			return existing, nil
		}
	}
	if err != nil && err != sql.ErrNoRows {
		return empty, err
	}
	d := e.devices[r.DeviceID]
	if d == nil {
		return empty, errors.New("unknown cash register")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	// Requests that waited for this device must recheck the durable operation ID.
	if old, h, err := e.operation(owner, r.OperationID); err == nil {
		if h != hash {
			return empty, errors.New("operation_id conflict")
		}
		if old.State != "queued" {
			return old, nil
		}
	}
	err = validateReceiptInput(d.config, r)
	if err != nil {
		return empty, err
	}
	var unresolved int
	if err = e.db.QueryRow(`SELECT count(*) FROM cash_operations WHERE device=? AND state IN ('sending','unknown','recovering','cancelling')`, r.DeviceID).Scan(&unresolved); err != nil {
		return empty, err
	}
	if unresolved > 0 {
		return empty, errors.New("device has an uncertain receipt; reconcile it before printing")
	}
	if err = d.connect(e.open); err != nil {
		return empty, err
	}
	identity, err := d.client.probe(ctx)
	if err != nil {
		d.fail(err)
		return empty, err
	}
	d.identity = identity
	if d.config.Type == "daisy-ro" && identity.Status[2]&0x40 == 0 {
		return empty, errors.New("Daisy must be in PC mode before printing")
	}
	if identity.Status[2]&0x28 != 0 {
		return empty, errors.New("device already has an open receipt; resolve it on the cash register")
	}
	if err = daisyPreflight(ctx, d.config, d.client, r); err != nil {
		return empty, err
	}
	r, err = resolvePLUReceipt(ctx, d.config, d.client.command, r)
	if err != nil {
		return empty, err
	}
	for _, item := range r.Items {
		group := item.VATGroup
		if group == 0 {
			group = d.config.VATGroup
		}
		if group < 1 || group > len(identity.VAT) || !identity.VAT[group-1].Enabled {
			return empty, fmt.Errorf("VAT group %d disabled on device", group)
		}
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	res, err := e.db.Exec(`INSERT INTO cash_operations(owner,id,device,hash,state,created,updated) VALUES(?,?,?,?,'sending',?,?) ON CONFLICT(owner,id) DO UPDATE SET state='sending' WHERE state='queued' AND cash_operations.hash=excluded.hash AND cash_operations.device=excluded.device`, owner, r.OperationID, r.DeviceID, hash, now, now)
	if err != nil {
		return empty, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return empty, errors.New("operation_id concurrently claimed")
	}
	result := Operation{Owner: owner, ID: r.OperationID, DeviceID: r.DeviceID, State: "sending", Created: now, Updated: now}
	cp := checkpoint{Receipt: r, Device: d.config, Serial: identity.Serial}
	if err = e.saveCheckpoint(owner, r.OperationID, cp); err != nil {
		return e.uncertain(owner, d, result, err)
	}
	return e.execute(ctx, owner, d, cp, result)
}
