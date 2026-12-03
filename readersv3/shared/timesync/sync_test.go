package timesync

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestFailureReturnsAdministratorInstructions(t *testing.T) {
	for _, os := range []string{"windows", "linux", "darwin"} {
		out := run(context.Background(), os, func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if _, ok := ctx.Deadline(); !ok {
				t.Fatal("unbounded process")
			}
			return []byte("access denied"), errors.New("denied")
		})
		if out.OK || !strings.Contains(out.Output, "access denied") || out.Commands == "" || out.UTC == "" {
			t.Fatal(out)
		}
	}
}
func TestUnsupportedDoesNotExecute(t *testing.T) {
	out := run(context.Background(), "unknown", func(context.Context, string, ...string) ([]byte, error) {
		t.Fatal("executed unsupported command")
		return nil, nil
	})
	if out.OK || out.Commands == "" {
		t.Fatal(out)
	}
}
func TestSuccessfulSync(t *testing.T) {
	out := run(context.Background(), "windows", func(_ context.Context, name string, args ...string) ([]byte, error) {
		if name != "powershell.exe" || !strings.Contains(strings.Join(args, " "), "PartOfDomain") {
			t.Fatal("missing domain-aware Windows plan")
		}
		return []byte("synchronized"), nil
	})
	if !out.OK {
		t.Fatal(out)
	}
}
