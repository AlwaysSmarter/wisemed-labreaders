package cashregister

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

type Department struct {
	UnitName string `json:"unit_name"`
	ID       int    `json:"id"`
	Name     string `json:"name"`
	VATGroup int    `json:"vat_group"`
	Unit     int    `json:"unit"`
}

func parseDaisyDepartment(s string, id int) (Department, error) {
	d := Department{ID: id}
	parts := strings.SplitN(s, "\n", 2)
	if len(parts) != 2 {
		return d, fmt.Errorf("invalid Daisy department %d", id)
	}
	head := strings.SplitN(parts[0], ",", 3)
	tail := strings.Split(parts[1], ",")
	if len(head) != 3 || head[0] != "P" || head[1] != strconv.Itoa(id) || len(tail) != 8 {
		return d, fmt.Errorf("invalid Daisy department data")
	}
	if !validText(head[2], 512) {
		return d, fmt.Errorf("invalid Daisy department name")
	}
	d.Name = head[2]
	group, err := daisyGroup(tail[0])
	if err != nil {
		return d, err
	}
	d.VATGroup = group
	d.Unit, err = strconv.Atoi(tail[7])
	if err != nil || d.Unit < 1 || d.Unit > 10 {
		return d, fmt.Errorf("invalid Daisy department unit")
	}
	return d, nil
}
func readDaisyDepartments(ctx context.Context, call pluCommand) ([]Department, error) {
	out := []Department{}
	constants, err := call(ctx, 128, "")
	if err != nil {
		return nil, err
	}
	raw, err := daisyRaw(constants)
	if err != nil {
		return nil, err
	}
	fields := strings.Split(raw, ",")
	if len(fields) < 22 {
		return nil, fmt.Errorf("invalid Daisy constants")
	}
	count, err := strconv.Atoi(fields[15])
	if err != nil || count < 1 || count > 200 {
		return nil, fmt.Errorf("unsupported Daisy department count")
	}
	for id := 1; id <= count; id++ {
		r, err := call(ctx, 131, "R"+strconv.Itoa(id))
		if err != nil {
			return nil, fmt.Errorf("department %d: %w", id, err)
		}
		raw, err := daisyRaw(r)
		if err != nil {
			return nil, err
		}
		if raw == "F" {
			continue
		}
		d, err := parseDaisyDepartment(raw, id)
		if err != nil {
			return nil, err
		}
		d.UnitName, err = validateDaisyUnit(ctx, call, d.Unit, Item{Quantity: "1.000"})
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, nil
}
func (e *Engine) Departments(ctx context.Context, id string) ([]Department, error) {
	var out []Department
	err := e.withCatalog(ctx, id, func(ctx context.Context, call pluCommand) error {
		// withCatalog holds the engine/config lock during this callback.
		if e.devices[id].config.Type != "daisy-ro" {
			return fmt.Errorf("department download currently supports Daisy Compact M")
		}
		var err error
		out, err = readDaisyDepartments(ctx, call)
		return err
	})
	return out, err
}
