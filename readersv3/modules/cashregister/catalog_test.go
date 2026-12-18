package cashregister

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func productResponse(code, price string) response {
	return response{fields: strings.Split("0|"+code+"|5|1|1|0|"+price+"|0.00|0.000|1.000|||||Analiza|0", "|")}
}
func TestCatalogPagination(t *testing.T) {
	calls := []string{}
	call := func(_ context.Context, code int, data string) (response, error) {
		if code != 107 {
			t.Fatal("unexpected command", code)
		}
		calls = append(calls, data)
		switch data {
		case "I\t":
			return response{fields: []string{"0", "100000", "3", "72"}}, nil
		case "L\t":
			return productResponse("90", "5.00"), nil
		case "F\t1\t":
			return productResponse("2", "1.00"), nil
		case "N\t":
			return productResponse("5", "2.00"), nil
		case "F\t6\t":
			return productResponse("90", "5.00"), nil
		}
		return response{}, fmt.Errorf("unexpected %q", data)
	}
	page, err := readCatalog(context.Background(), call, 1, 2)
	if err != nil || len(page.Products) != 2 || page.Next != 6 || page.Total != 3 {
		t.Fatal(page, err)
	}
	page, err = readCatalog(context.Background(), call, page.Next, 2)
	if err != nil || len(page.Products) != 1 || page.Next != 0 {
		t.Fatal(page, err)
	}
	if len(calls) != 7 {
		t.Fatal(calls)
	}
}
func TestCatalogRejectsBrokenCursor(t *testing.T) {
	call := func(_ context.Context, _ int, data string) (response, error) {
		if data == "I\t" {
			return response{fields: []string{"0", "100000", "3", "72"}}, nil
		}
		if data == "L\t" {
			return productResponse("9", "1.00"), nil
		}
		return productResponse("2", "1.00"), nil
	}
	if _, err := readCatalog(context.Background(), call, 1, 3); err == nil {
		t.Fatal("duplicate cursor accepted")
	}
}
func TestMatchCashServices(t *testing.T) {
	call := func(_ context.Context, _ int, data string) (response, error) {
		if data != "R\t2\t" {
			t.Fatal(data)
		}
		return productResponse("2", "12.34"), nil
	}
	out, err := matchServices(context.Background(), call, []CashService{{Code: "002", CashPrice: "12.34"}})
	if err != nil || out[0].Status != "matched" {
		t.Fatal(out, err)
	}
	out, err = matchServices(context.Background(), call, []CashService{{Code: "2", CashPrice: "13.00"}})
	if err != nil || out[0].Status != "price_differs" {
		t.Fatal(out, err)
	}
	if err := validateServices([]CashService{{Code: "2", CashPrice: "1.00"}, {Code: "002", CashPrice: "2.00"}}); err == nil {
		t.Fatal("ambiguous matching accepted")
	}
	failed := func(context.Context, int, string) (response, error) { return response{}, fmt.Errorf("disconnected") }
	if _, err := matchServices(context.Background(), failed, []CashService{{Code: "2", CashPrice: "1.00"}}); err == nil {
		t.Fatal("connection loss treated as missing product")
	}
}
func TestCatalogEmptyAndInvalid(t *testing.T) {
	calls := 0
	call := func(context.Context, int, string) (response, error) {
		calls++
		return response{fields: []string{"0", "100000", "0", "72"}}, nil
	}
	page, err := readCatalog(context.Background(), call, 1, 100)
	if err != nil || len(page.Products) != 0 || calls != 1 {
		t.Fatal(page, err, calls)
	}
	if _, err := readCatalog(context.Background(), call, 1, 101); err == nil {
		t.Fatal("unbounded page")
	}
	bad := productResponse("2", "garbage")
	if _, err := parseProduct(bad); err == nil {
		t.Fatal("invalid price")
	}
}
