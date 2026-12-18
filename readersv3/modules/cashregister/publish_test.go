package cashregister

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"
)

func productReply(p PLUProduct) response {
	return response{fields: []string{"0", p.Code, strconv.Itoa(p.VATGroup), strconv.Itoa(p.Department), strconv.Itoa(p.Group), strconv.Itoa(p.PriceType), p.Price, "0.00", "0.000", p.Stock, p.Barcodes[0], p.Barcodes[1], p.Barcodes[2], p.Barcodes[3], p.Name, strconv.Itoa(p.Unit)}}
}
func TestPublishVerificationAndLostAcknowledgement(t *testing.T) {
	for _, lost := range []bool{false, true} {
		t.Run(fmt.Sprint(lost), func(t *testing.T) {
			d := testDevice()
			d.Model = "dp25-ro-2018"
			original, _ := parseProduct(productResponse("2", "12.34"))
			original.Barcodes[0] = "1234567890123"
			current := original
			wanted := original
			wanted.Price = "15.00"
			writes := 0
			call := func(_ context.Context, code int, data string) (response, error) {
				if code != 107 {
					t.Fatal(code)
				}
				switch {
				case data == "I\t":
					return response{fields: []string{"0", "100000", "1", "72"}}, nil
				case strings.HasPrefix(data, "P\t"):
					writes++
					f := strings.Split(data, "\t")
					if f[7] != "" || f[9] != original.Barcodes[0] || f[8] != original.Stock {
						t.Fatal("stock/barcode modified", f)
					}
					current = wanted
					if lost {
						return response{}, fmt.Errorf("lost acknowledgement")
					}
					return response{fields: []string{"0"}}, nil
				default:
					return productReply(current), nil
				}
			}
			req := PublishRequest{Confirm: true, Product: wanted, Expected: &original}
			result, err := publishProduct(context.Background(), d, call, req)
			if lost {
				if err == nil || result.State != "unknown" {
					t.Fatal(result, err)
				}
			} else {
				if err != nil || result.State != "confirmed" {
					t.Fatal(result, err)
				}
			}
			result, err = publishProduct(context.Background(), d, call, req)
			if err != nil || result.State != "unchanged" || writes != 1 {
				t.Fatal("repeated publication", result, err, writes)
			}
		})
	}
}
func TestPublishRejectsStaleSnapshot(t *testing.T) {
	d := testDevice()
	old, _ := parseProduct(productResponse("2", "12.34"))
	wanted := old
	wanted.Price = "15.00"
	call := func(_ context.Context, _ int, data string) (response, error) {
		if strings.HasPrefix(data, "P") {
			t.Fatal("must not write")
		}
		if data == "I\t" {
			return response{fields: []string{"0", "100000", "1", "72"}}, nil
		}
		return productResponse("2", "14.00"), nil
	}
	result, err := publishProduct(context.Background(), d, call, PublishRequest{Confirm: true, Product: wanted, Expected: &old})
	if err == nil || result.State != "not_sent" {
		t.Fatal(result, err)
	}
}
func TestPublishCreateAndValidation(t *testing.T) {
	d := testDevice()
	p, _ := parseProduct(productResponse("2", "12.34"))
	writes := 0
	call := func(_ context.Context, _ int, data string) (response, error) {
		if data == "I\t" {
			return response{fields: []string{"0", "100000", "0", "72"}}, nil
		}
		if strings.HasPrefix(data, "P\t") {
			writes++
			return response{fields: []string{"0"}}, nil
		}
		return productReply(p), nil
	}
	result, err := publishProduct(context.Background(), d, call, PublishRequest{Confirm: true, Create: true, Product: p})
	if err != nil || result.State != "confirmed" || writes != 1 {
		t.Fatal(result, err)
	}
	p.Name = "bad\tname"
	_, err = publishProduct(context.Background(), d, call, PublishRequest{Confirm: true, Create: true, Product: p})
	if err == nil || writes != 1 {
		t.Fatal("injection accepted")
	}
}
