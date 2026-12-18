package cashregister

import (
	"context"
	"fmt"
	"strconv"
)

// Validate caller intent without accepting caller-supplied catalogue snapshots.
// Placeholder prices below are used only for structural validation, never sent.
func validateReceiptInput(d Device, r Receipt) error {
	copyR := r
	copyR.Items = append([]Item(nil), r.Items...)
	for i, item := range r.Items {
		if d.Mode == "cash-register" {
			if d.Model != "dp25-ro-2018" && d.Model != "daisy-compact-m-ro" {
				return fmt.Errorf("PLU receipts require a supported model")
			}
			if _, err := pluCode(item.PLU); err != nil {
				return err
			}
			if item.Name != "" || item.UnitPrice != "" || item.VATGroup != 0 || item.Unit != "" {
				return fmt.Errorf("PLU items accept only plu and quantity; name, price and VAT come from the register")
			}
			if item.Quantity == "" {
				item.Quantity = "1.000"
			}
			if _, err := scaled(item.Quantity, 3, 99999999); err != nil {
				return err
			}
			item.Name = "PLU"
			item.UnitPrice = "0.01"
			copyR.Items[i] = item
		} else if item.PLU != "" {
			return fmt.Errorf("select Cash Register mode to send PLU receipts")
		}
	}
	_, err := receiptCommands(d, copyR)
	return err
}
func resolvePLUReceipt(ctx context.Context, d Device, call pluCommand, r Receipt) (Receipt, error) {
	if d.Mode != "cash-register" {
		return r, nil
	}
	r.Items = append([]Item(nil), r.Items...)
	for i, item := range r.Items {
		code, err := pluCode(item.PLU)
		if err != nil {
			return r, err
		}
		result, err := call(ctx, 107, fmt.Sprintf("R\t%d\t", code))
		if err != nil {
			return r, err
		}
		p, err := parseProduct(result)
		if err != nil {
			return r, err
		}
		if p.Code != strconv.Itoa(code) {
			return r, fmt.Errorf("PLU response mismatch")
		}
		if d.Type == "daisy-ro" {
			item.Unit, err = validateDaisyUnit(ctx, call, p.Unit, item)
			if err != nil {
				return r, err
			}
		}
		item.PLU = p.Code
		item.Name = p.Name
		item.UnitPrice = p.Price
		item.VATGroup = p.VATGroup
		if item.Quantity == "" {
			item.Quantity = "1.000"
		}
		r.Items[i] = item
	}
	_, err := receiptCommands(d, r)
	return r, err
}
func verifyPLUItem(ctx context.Context, d Device, call pluCommand, item Item) error {
	result, err := call(ctx, 107, "R\t"+item.PLU+"\t")
	if err != nil {
		return err
	}
	p, err := parseProduct(result)
	if err != nil {
		return err
	}
	if d.Type == "daisy-ro" {
		if _, err = validateDaisyUnit(ctx, call, p.Unit, item); err != nil {
			return err
		}
	}
	c := client{encoding: d.Encoding}
	a, ae := c.encode(item.Name)
	b, be := c.encode(p.Name)
	if p.Code != item.PLU || p.Price != item.UnitPrice || p.VATGroup != item.VATGroup || ae != nil || be != nil || string(a) != string(b) {
		return fmt.Errorf("PLU %s changed since receipt preparation; recovery stopped", item.PLU)
	}
	return nil
}
