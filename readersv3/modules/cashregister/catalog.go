package cashregister

import (
	"context"
	"fmt"
	"strconv"
	"time"
)

type PLUProduct struct {
	Barcodes   [4]string `json:"barcodes"`
	Code       string    `json:"code"`
	Name       string    `json:"name"`
	Price      string    `json:"price"`
	VATGroup   int       `json:"vat_group"`
	Department int       `json:"department"`
	Group      int       `json:"group"`
	PriceType  int       `json:"price_type"`
	Unit       int       `json:"unit"`
	Stock      string    `json:"stock"`
}
type CatalogPage struct {
	SkippedUnnamed []string     `json:"skipped_unnamed,omitempty"`
	Products       []PLUProduct `json:"products"`
	Total          int          `json:"total"`
	Next           int          `json:"next,omitempty"`
}
type CashService struct {
	Code      string `json:"code"`
	Name      string `json:"name"`
	CashPrice string `json:"cash_price"`
}
type ServiceMatch struct {
	Service CashService `json:"service"`
	Product *PLUProduct `json:"product,omitempty"`
	Status  string      `json:"status"`
	Error   string      `json:"error,omitempty"`
}
type pluCommand func(context.Context, int, string) (response, error)

func pluCode(code string) (int, error) {
	if code == "" {
		return 0, fmt.Errorf("service code must be a numeric PLU code")
	}
	for _, c := range code {
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("invalid PLU code %q", code)
		}
	}
	n, err := strconv.Atoi(code)
	if err != nil || n < 1 || n > 100000 {
		return 0, fmt.Errorf("PLU code out of range")
	}
	return n, nil
}
func parseProduct(r response) (PLUProduct, error) {
	var p PLUProduct
	f := r.fields
	if len(f) != 16 || f[0] != "0" {
		return p, fmt.Errorf("invalid PLU response")
	}
	n, err := pluCode(f[1])
	if err != nil {
		return p, err
	}
	p.Code = strconv.Itoa(n)
	for _, field := range []struct {
		s        string
		v        *int
		min, max int
	}{{f[2], &p.VATGroup, 1, 7}, {f[3], &p.Department, 0, 200}, {f[4], &p.Group, 1, 99}, {f[5], &p.PriceType, 0, 2}, {f[15], &p.Unit, 0, 19}} {
		n, err := strconv.Atoi(field.s)
		if err != nil || n < field.min || n > field.max {
			return p, fmt.Errorf("invalid PLU metadata")
		}
		*field.v = n
	}
	cents, err := money(f[6])
	if err != nil {
		return p, fmt.Errorf("invalid PLU price: %w", err)
	}
	if !validText(f[14], 512) || f[14] == "" {
		name := f[14]
		if len(name) > 512 {
			name = name[:512]
		}
		return p, fmt.Errorf("invalid PLU name: code=%s bytes=%d name=%q hex=% X", p.Code, len(f[14]), name, []byte(name))
	}
	p.Price = amount(cents)
	p.Name = f[14]
	p.Stock = f[9]
	copy(p.Barcodes[:], f[10:14])
	return p, nil
}
func readCatalog(ctx context.Context, call pluCommand, start, limit int) (CatalogPage, error) {
	out := CatalogPage{Products: []PLUProduct{}}
	if start < 1 || start > 100000 || limit < 1 || limit > 100 {
		return out, fmt.Errorf("start must be 1..100000 and limit 1..100")
	}
	info, err := call(ctx, 107, "I\t")
	if err != nil {
		return out, err
	}
	if len(info.fields) != 4 {
		return out, fmt.Errorf("invalid catalogue information")
	}
	out.Total, err = strconv.Atoi(info.fields[2])
	if err != nil || out.Total < 0 || out.Total > 100000 {
		return out, fmt.Errorf("invalid catalogue count")
	}
	if out.Total == 0 {
		return out, nil
	}
	last, err := call(ctx, 107, "L\t")
	if err != nil {
		return out, err
	}
	lastProduct, err := parseProduct(last)
	if err != nil {
		return out, err
	}
	lastCode, _ := pluCode(lastProduct.Code)
	if start > lastCode {
		return out, nil
	}
	data := fmt.Sprintf("F\t%d\t", start)
	previous := start - 1
	for len(out.Products) < limit {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		result, err := call(ctx, 107, data)
		if err != nil {
			return out, err
		}
		p, err := parseProduct(result)
		if err != nil {
			return out, err
		}
		code, _ := pluCode(p.Code)
		if code <= previous || code > lastCode {
			return out, fmt.Errorf("catalogue cursor changed or did not advance; refresh catalogue")
		}
		out.Products = append(out.Products, p)
		previous = code
		if code == lastCode {
			return out, nil
		}
		data = "N\t"
	}
	out.Next = previous + 1
	return out, nil
}
func validateServices(services []CashService) error {
	if len(services) == 0 || len(services) > 100 {
		return fmt.Errorf("send 1..100 services per matching request")
	}
	seen := map[int]bool{}
	for _, s := range services {
		code, err := pluCode(s.Code)
		if err != nil {
			return err
		}
		if seen[code] {
			return fmt.Errorf("duplicate service/PLU code %s", s.Code)
		}
		seen[code] = true
		if _, err := scaled(s.CashPrice, 2, 999999999); err != nil {
			return fmt.Errorf("service %s cash price: %w", s.Code, err)
		}
		if !validText(s.Name, 4096) {
			return fmt.Errorf("invalid service name")
		}
	}
	return nil
}
func matchServices(ctx context.Context, call pluCommand, services []CashService) ([]ServiceMatch, error) {
	if err := validateServices(services); err != nil {
		return nil, err
	}
	out := make([]ServiceMatch, 0, len(services))
	for _, s := range services {
		code, _ := pluCode(s.Code)
		r, err := call(ctx, 107, fmt.Sprintf("R\t%d\t", code))
		if err != nil {
			return nil, fmt.Errorf("reading PLU %s: %w", s.Code, err)
		}
		p, err := parseProduct(r)
		if err != nil {
			return nil, err
		}
		if p.Code != strconv.Itoa(code) {
			return nil, fmt.Errorf("PLU response code mismatch")
		}
		want, _ := scaled(s.CashPrice, 2, 999999999)
		have, _ := money(p.Price)
		status := "matched"
		if want != have {
			status = "price_differs"
		}
		out = append(out, ServiceMatch{Service: s, Product: &p, Status: status})
	}
	return out, nil
}
func (e *Engine) withCatalog(ctx context.Context, id string, fn func(context.Context, pluCommand) error) error {
	e.mu.RLock()
	defer e.mu.RUnlock()
	d := e.devices[id]
	if e.closed || d == nil || !d.config.Enabled {
		return fmt.Errorf("device unavailable")
	}
	if d.config.Model != "dp25-ro-2018" && d.config.Model != "daisy-compact-m-ro" {
		return fmt.Errorf("select a supported model before accessing PLU catalogues")
	}
	if !d.mu.TryLock() {
		return fmt.Errorf("cash register busy")
	}
	defer d.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if err := d.connect(e.open); err != nil {
		return err
	}
	err := fn(ctx, d.client.command)
	if err != nil {
		d.fail(err)
	}
	return err
}
func (e *Engine) Catalog(ctx context.Context, id string, start, limit int) (CatalogPage, error) {
	var out CatalogPage
	err := e.withCatalog(ctx, id, func(ctx context.Context, _ pluCommand) error {
		var err error
		out, err = e.devices[id].client.listCatalog(ctx, start, limit)
		return err
	})
	return out, err
}
func (e *Engine) MatchServices(ctx context.Context, id string, services []CashService) ([]ServiceMatch, error) {
	if err := validateServices(services); err != nil {
		return nil, err
	}
	var out []ServiceMatch
	err := e.withCatalog(ctx, id, func(ctx context.Context, call pluCommand) error {
		var err error
		out, err = matchServices(ctx, call, services)
		return err
	})
	return out, err
}
