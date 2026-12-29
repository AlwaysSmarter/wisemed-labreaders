package cashregister

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

func productFields(p PLUProduct) response {
	return response{fields: []string{"0", p.Code, strconv.Itoa(p.VATGroup), strconv.Itoa(p.Department), strconv.Itoa(p.Group), strconv.Itoa(p.PriceType), p.Price, "0.00", "0.000", p.Stock, p.Barcodes[0], p.Barcodes[1], p.Barcodes[2], p.Barcodes[3], p.Name, strconv.Itoa(p.Unit)}}
}
func (c *client) daisyProduct(ctx context.Context, s string) (PLUProduct, error) {
	var p PLUProduct
	s = strings.TrimRight(strings.ReplaceAll(s, "\r\n", "\n"), "\r\n")
	sides := strings.SplitN(s, "\n", 2)
	if len(sides) != 2 {
		return p, fmt.Errorf("invalid Daisy PLU response")
	}
	f := strings.SplitN(sides[0], ",", 8)
	tail := strings.Split(sides[1], ",")
	if len(f) != 8 || f[0] != "P" || len(tail) != 4 {
		return p, fmt.Errorf("invalid Daisy PLU data")
	}
	code, err := pluCode(f[1])
	if err != nil || code > 30000 {
		return p, fmt.Errorf("invalid Daisy PLU code")
	}
	p.Code = strconv.Itoa(code)
	price, err := daisyAmount(f[4])
	if err != nil {
		return p, err
	}
	p.Price = amount(price)
	p.Name = f[7]
	p.Barcodes[0] = tail[0]
	p.Stock = tail[3]
	p.Group = 1
	p.Department, err = strconv.Atoi(tail[1])
	if err != nil || p.Department < 1 || p.Department > 200 {
		return p, fmt.Errorf("unsupported Daisy service department")
	}
	_, p.VATGroup, p.Unit, err = c.daisyDepartmentInfo(ctx, p.Department)
	if err != nil {
		return p, err
	}
	reported, err := daisyGroup(f[3])
	if err != nil || reported != p.VATGroup {
		return p, fmt.Errorf("Daisy PLU department VAT mismatch")
	}
	return p, nil
}
func (c *client) daisyPLU(ctx context.Context, data string) (response, error) {
	f := strings.Split(strings.TrimSuffix(data, "\t"), "\t")
	empty := response{}
	if len(f) == 0 {
		return empty, fmt.Errorf("invalid catalogue command")
	}
	switch f[0] {
	case "I":
		c.catalog = nil
		seen := map[string]bool{}
		query := "F0"
		for n := 0; n <= 30000; n++ {
			s, _, err := c.daisyRead(ctx, 107, query)
			if err != nil {
				return empty, err
			}
			if s == "F" {
				sort.Slice(c.catalog, func(i, j int) bool { return mustCode(c.catalog[i].Code) < mustCode(c.catalog[j].Code) })
				return response{fields: []string{"0", "30000", strconv.Itoa(len(c.catalog)), "30"}}, nil
			}
			if n == 30000 {
				return empty, fmt.Errorf("Daisy catalogue exceeds model capacity")
			}
			p, err := c.daisyProduct(ctx, s)
			if err != nil {
				return empty, err
			}
			if seen[p.Code] {
				return empty, fmt.Errorf("Daisy catalogue cursor did not advance")
			}
			seen[p.Code] = true
			c.catalog = append(c.catalog, p)
			query = "N"
		}
	case "L":
		if len(c.catalog) == 0 {
			return empty, fmt.Errorf("Daisy catalogue empty")
		}
		return productFields(c.catalog[len(c.catalog)-1]), nil
	case "F":
		if len(f) != 2 {
			return empty, fmt.Errorf("invalid catalogue start")
		}
		start, err := pluCode(f[1])
		if err != nil {
			return empty, err
		}
		for i, p := range c.catalog {
			if mustCode(p.Code) >= start {
				c.cursor = i + 1
				return productFields(p), nil
			}
		}
		return empty, fmt.Errorf("Daisy PLU not found")
	case "N":
		if c.cursor >= len(c.catalog) {
			return empty, fmt.Errorf("Daisy catalogue exhausted")
		}
		p := c.catalog[c.cursor]
		c.cursor++
		return productFields(p), nil
	case "R":
		if len(f) != 2 {
			return empty, fmt.Errorf("invalid PLU read")
		}
		code, err := pluCode(f[1])
		if err != nil || code > 30000 {
			return empty, fmt.Errorf("Daisy PLU must be 1..30000")
		}
		s, _, err := c.daisyRead(ctx, 107, "R"+strconv.Itoa(code))
		if err != nil {
			return empty, err
		}
		p, err := c.daisyProduct(ctx, s)
		if err != nil {
			return empty, err
		}
		if p.Code != strconv.Itoa(code) {
			return empty, fmt.Errorf("Daisy PLU response mismatch")
		}
		return productFields(p), nil
	case "P":
		if len(f) != 15 {
			return empty, fmt.Errorf("invalid PLU programming fields")
		}
		code, err := pluCode(f[1])
		if err != nil || code > 30000 {
			return empty, fmt.Errorf("Daisy PLU must be 1..30000")
		}
		if f[4] != "1" || f[5] != "0" || f[7] != "" || f[10] != "" || f[11] != "" || f[12] != "" {
			return empty, fmt.Errorf("Daisy supports one barcode, fixed price, no stock-add flag or inventory group")
		}
		dept, err := strconv.Atoi(f[3])
		if err != nil {
			return empty, err
		}
		_, group, unit, err := c.daisyDepartmentInfo(ctx, dept)
		if err != nil {
			return empty, err
		}
		if f[2] != strconv.Itoa(group) || f[14] != strconv.Itoa(unit) {
			return empty, fmt.Errorf("Daisy product VAT and unit must match the programmed department")
		}
		s, _, err := c.daisyRead(ctx, 107, fmt.Sprintf("P%s%d,%s,%s\n%s,%d,1,%s", daisyTax(group), code, f[6], f[13], f[9], dept, f[8]))
		if err != nil {
			return empty, err
		}
		if !strings.HasPrefix(s, "P,") {
			return empty, fmt.Errorf("Daisy refused product programming: %s", s)
		}
		return response{fields: []string{"0"}}, nil
	}
	return empty, fmt.Errorf("unsupported Daisy catalogue operation")
}

// Filter only the display snapshot. Publication must still see occupied codes
// and direct reads for receipts and matching must retain strict validation.
func (c *client) listCatalog(ctx context.Context, start, limit int) (CatalogPage, error) {
	if !c.daisy {
		return readCatalog(ctx, c.command, start, limit)
	}
	var skipped []string
	call := func(ctx context.Context, cmd int, data string) (response, error) {
		r, err := c.command(ctx, cmd, data)
		if err == nil && data == "I\t" {
			visible := c.catalog[:0]
			for _, p := range c.catalog {
				if p.Name == "" && p.Price == "0.00" {
					skipped = append(skipped, p.Code)
					continue
				}
				visible = append(visible, p)
			}
			c.catalog = visible
			r.fields[2] = strconv.Itoa(len(visible))
		}
		return r, err
	}
	page, err := readCatalog(ctx, call, start, limit)
	page.SkippedUnnamed = skipped
	return page, err
}
