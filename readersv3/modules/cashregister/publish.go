package cashregister

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

type PublishRequest struct {
	Confirm  bool        `json:"confirm"`
	Product  PLUProduct  `json:"product"`
	Expected *PLUProduct `json:"expected,omitempty"`
	Create   bool        `json:"create"`
}
type PublishResult struct {
	State        string     `json:"state"`
	Product      PLUProduct `json:"product"`
	OriginalName string     `json:"original_name,omitempty"`
	Error        string     `json:"error,omitempty"`
}

func normalizeProduct(d Device, p PLUProduct) (PLUProduct, error) {
	code, err := pluCode(p.Code)
	if err != nil {
		return p, err
	}
	p.Code = strconv.Itoa(code)
	name, err := itemName(d, p.Name)
	if err != nil {
		return p, err
	}
	if strings.TrimSpace(name) == "" {
		return p, fmt.Errorf("product name required")
	}
	p.Name = name
	price, err := money(p.Price)
	if err != nil {
		return p, err
	}
	p.Price = amount(price)
	stock, err := scaled(p.Stock, 3, 99999999)
	if err != nil {
		return p, fmt.Errorf("stock must be 0.001..99999.999")
	}
	p.Stock = fmt.Sprintf("%d.%03d", stock/1000, stock%1000)
	if p.VATGroup < 1 || p.VATGroup > 7 || p.Department < 0 || p.Department > departmentLimit(d) || p.Group < 1 || p.Group > 99 || p.PriceType < 0 || p.PriceType > 2 || p.Unit < 0 || p.Unit > 19 {
		return p, fmt.Errorf("invalid PLU metadata")
	}
	for _, b := range p.Barcodes {
		if len(b) > 13 {
			return p, fmt.Errorf("barcode too long")
		}
		for _, c := range b {
			if c < '0' || c > '9' {
				return p, fmt.Errorf("barcode must contain digits")
			}
		}
	}
	return p, nil
}
func sameProduct(d Device, a, b PLUProduct) bool {
	// Compare wire text, accounting for Romanian comma/cedilla encoding aliases.
	c := client{encoding: d.Encoding}
	an, ae := c.encode(a.Name)
	bn, be := c.encode(b.Name)
	if ae != nil || be != nil || string(an) != string(bn) {
		return false
	}
	a.Name = ""
	b.Name = ""
	ap, ae := money(a.Price)
	bp, be := money(b.Price)
	if ae != nil || be != nil || ap != bp {
		return false
	}
	a.Price = ""
	b.Price = ""
	aq, ae := scaled(a.Stock, 3, 99999999)
	bq, be := scaled(b.Stock, 3, 99999999)
	if ae != nil || be != nil || aq != bq {
		return false
	}
	a.Stock = ""
	b.Stock = ""
	ac, ae := pluCode(a.Code)
	bc, be := pluCode(b.Code)
	if ae != nil || be != nil || ac != bc {
		return false
	}
	a.Code = ""
	b.Code = ""
	return a == b
}
func publishProduct(ctx context.Context, d Device, call pluCommand, req PublishRequest) (PublishResult, error) {
	out := PublishResult{State: "not_sent"}
	if !req.Confirm {
		return out, fmt.Errorf("confirm is required")
	}
	if req.Create == (req.Expected != nil) {
		return out, fmt.Errorf("provide either create:true or expected product snapshot")
	}
	p, err := normalizeProduct(d, req.Product)
	if err != nil {
		return out, err
	}
	out.Product = p
	if p.Name != req.Product.Name {
		out.OriginalName = req.Product.Name
	}
	if req.Expected != nil {
		code, err := pluCode(req.Expected.Code)
		if err != nil || strconv.Itoa(code) != p.Code {
			return out, fmt.Errorf("expected product code mismatch")
		}
	}
	page, err := readCatalog(ctx, call, mustCode(p.Code), 1)
	if err != nil {
		return out, err
	}
	var current *PLUProduct
	if len(page.Products) > 0 && page.Products[0].Code == p.Code {
		current = &page.Products[0]
	}
	if current != nil && sameProduct(d, *current, p) {
		out.State = "unchanged"
		out.Product = *current
		return out, nil
	}
	if req.Create {
		if current != nil {
			return out, fmt.Errorf("PLU already exists; refresh and use expected snapshot")
		}
	} else {
		if current == nil || !sameProduct(d, *current, *req.Expected) {
			return out, fmt.Errorf("PLU changed since reading; refresh before publishing")
		}
	}
	data := strings.Join([]string{"P", p.Code, strconv.Itoa(p.VATGroup), strconv.Itoa(p.Department), strconv.Itoa(p.Group), strconv.Itoa(p.PriceType), p.Price, "", p.Stock, p.Barcodes[0], p.Barcodes[1], p.Barcodes[2], p.Barcodes[3], p.Name, strconv.Itoa(p.Unit), ""}, "\t")
	c := client{encoding: d.Encoding}
	wire, err := c.encode(data)
	if err != nil {
		return out, err
	}
	if _, err = frame(32, 107, wire); err != nil {
		return out, err
	}
	if err = ctx.Err(); err != nil {
		return out, err
	}
	out.State = "unknown"
	if _, err = call(ctx, 107, data); err != nil {
		out.Error = "Publication outcome uncertain; read catalogue before retrying: " + err.Error()
		return out, fmt.Errorf("%s", out.Error)
	}
	result, err := call(ctx, 107, "R\t"+p.Code+"\t")
	if err != nil {
		out.Error = "Publication acknowledged but verification failed: " + err.Error()
		return out, fmt.Errorf("%s", out.Error)
	}
	actual, err := parseProduct(result)
	if err != nil || !sameProduct(d, actual, p) {
		out.Error = "Published product could not be verified; refresh catalogue"
		return out, fmt.Errorf("%s", out.Error)
	}
	out.State = "confirmed"
	out.Product = actual
	return out, nil
}
func mustCode(s string) int { n, _ := pluCode(s); return n }
func (e *Engine) PublishProduct(ctx context.Context, id string, req PublishRequest) (PublishResult, error) {
	out := PublishResult{State: "not_sent"}
	e.mu.RLock()
	defer e.mu.RUnlock()
	e.reservationMu.Lock()
	defer e.reservationMu.Unlock()
	d := e.devices[id]
	if e.closed || d == nil || !d.config.Enabled {
		return out, fmt.Errorf("device unavailable")
	}
	if d.config.Model != "dp25-ro-2018" && d.config.Model != "daisy-compact-m-ro" {
		return out, fmt.Errorf("PLU publication requires a supported model")
	}
	if !d.mu.TryLock() {
		return out, fmt.Errorf("cash register busy")
	}
	defer d.mu.Unlock()
	if !req.Confirm {
		return out, fmt.Errorf("confirm is required")
	}
	if _, err := normalizeProduct(d.config, req.Product); err != nil {
		return out, err
	}
	var pending int
	if err := e.db.QueryRow(`SELECT count(*) FROM cash_operations WHERE device=? AND state IN ('queued','sending','unknown','recovering','cancelling')`, id).Scan(&pending); err != nil {
		return out, err
	}
	if pending > 0 {
		return out, fmt.Errorf("finish or recover the pending receipt before publishing products")
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if err := d.connect(e.open); err != nil {
		return out, err
	}
	state, err := d.client.fiscalState(ctx)
	if err != nil {
		d.fail(err)
		return out, err
	}
	if state.Open {
		return out, fmt.Errorf("close the open receipt before publishing products")
	}
	out, err = publishProduct(ctx, d.config, d.client.command, req)
	if err != nil {
		d.fail(err)
	}
	return out, err
}

func departmentLimit(d Device) int {
	if d.Type == "daisy-ro" {
		return 200
	}
	return 99
}
