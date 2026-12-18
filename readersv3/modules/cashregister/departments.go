package cashregister

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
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
	s = strings.TrimRight(strings.ReplaceAll(s, "\r\n", "\n"), "\r\n")
	parts := strings.SplitN(s, "\n", 2)
	if len(parts) != 2 {
		return d, daisyDepartmentError(id, s, "lipsește separatorul numelui")
	}
	head := strings.SplitN(parts[0], ",", 3)
	tail := strings.Split(parts[1], ",")
	if len(head) != 3 || head[0] != "P" || len(tail) != 8 {
		return d, daisyDepartmentError(id, s, "format neașteptat: sunt necesare P,număr,nume și 8 câmpuri după separator")
	}
	returnedID, err := strconv.Atoi(strings.TrimSpace(head[1]))
	if err != nil || returnedID != id {
		return d, daisyDepartmentError(id, s, "numărul departamentului din răspuns nu corespunde cererii")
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
	d.Unit, err = strconv.Atoi(strings.TrimSpace(tail[7]))
	if err != nil || d.Unit < 1 || d.Unit > 10 {
		return d, fmt.Errorf("invalid Daisy department unit")
	}
	return d, nil
}

// Keep protocol failures actionable without accepting unknown layouts or inventing VAT data.
func daisyDepartmentError(id int, raw, detail string) error {
	if len(raw) > 512 {
		raw = raw[:512] + "…"
	}
	return fmt.Errorf("Citire departament Daisy %d (comanda 131 R%d): %s; răspuns primit: %q", id, id, detail, raw)
}
func departmentLogger(loggers []func(string, ...interface{})) func(string, ...interface{}) {
	if len(loggers) > 0 && loggers[0] != nil {
		return loggers[0]
	}
	return func(string, ...interface{}) {}
}

func readDaisyDepartments(ctx context.Context, call pluCommand, loggers ...func(string, ...interface{})) ([]Department, error) {
	logf := departmentLogger(loggers)
	original := call
	call = func(ctx context.Context, cmd int, data string) (response, error) {
		started := time.Now()
		logf("stage=send command=%d payload=%q", cmd, data)
		r, err := original(ctx, cmd, data)
		logf("stage=receive command=%d elapsed_ms=%d status=% X fields=%d error=%v", cmd, time.Since(started).Milliseconds(), r.status, len(r.fields), err)
		for i, field := range r.fields {
			if i >= 32 {
				logf("stage=receive remaining_fields=%d omitted=true", len(r.fields)-i)
				break
			}
			raw := field
			if len(raw) > 2048 {
				raw = raw[:2048]
			}
			logf("stage=payload command=%d field=%d bytes=%d truncated=%t text=%q hex=% X", cmd, i, len(field), len(raw) != len(field), raw, []byte(raw))
		}
		return r, err
	}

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
	logf("stage=constants fields=%d", len(fields))
	if len(fields) < 22 {
		return nil, fmt.Errorf("invalid Daisy constants")
	}
	logf("stage=department-count field_index=15 value=%q", fields[15])
	count, err := strconv.Atoi(fields[15])
	if err != nil || count < 1 || count > 200 {
		return nil, fmt.Errorf("unsupported Daisy department count")
	}
	logf("stage=enumerate count=%d", count)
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
			logf("stage=skip department=%d reason=not-found", id)
			continue
		}
		logf("stage=parse department=%d lines=%d", id, len(strings.Split(raw, "\n")))
		d, err := parseDaisyDepartment(raw, id)
		if err != nil {
			return nil, err
		}
		logf("stage=parsed department=%d name=%q vat_group=%d unit=%d", d.ID, d.Name, d.VATGroup, d.Unit)
		d.UnitName, err = validateDaisyUnit(ctx, call, d.Unit, Item{Quantity: "1.000"})
		if err != nil {
			return nil, err
		}
		logf("stage=unit department=%d unit=%d name=%q", d.ID, d.Unit, d.UnitName)
		out = append(out, d)
	}
	return out, nil
}
func (e *Engine) Departments(ctx context.Context, id string, loggers ...func(string, ...interface{})) ([]Department, error) {
	logger := departmentLogger(loggers)
	started := time.Now()
	trace := strconv.FormatInt(started.UnixNano(), 36)
	logf := func(format string, args ...interface{}) {
		logger("cash-register action=departments trace=%s device=%q "+format, append([]interface{}{trace, id}, args...)...)
	}
	logf("stage=start")
	var out []Department
	err := e.withCatalog(ctx, id, func(ctx context.Context, call pluCommand) error {
		// withCatalog holds the engine/config lock during this callback.
		cfg := e.devices[id].config
		logf("stage=connected port=%q model=%q type=%q baud=%d data_bits=%d parity=%q stop_bits=%q timeout_ms=%d", cfg.Port, cfg.Model, cfg.Type, cfg.BaudRate, cfg.DataBits, cfg.Parity, cfg.StopBits, cfg.TimeoutMS)
		if e.devices[id].config.Type != "daisy-ro" {
			return fmt.Errorf("department download currently supports Daisy Compact M")
		}
		var err error
		out, err = readDaisyDepartments(ctx, call, logf)
		return err
	})
	logf("stage=finish departments=%d elapsed_ms=%d error=%v", len(out), time.Since(started).Milliseconds(), err)
	return out, err
}
