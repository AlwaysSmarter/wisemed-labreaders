package siui

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

type queueLogRuntime struct {
	testRuntime
	logs []string
}

func (r *queueLogRuntime) Logf(format string, args ...interface{}) {
	r.logs = append(r.logs, fmt.Sprintf(format, args...))
}

func TestQueueRejectionPersistenceFailuresAreLogged(t *testing.T) {
	for _, broken := range []string{"", "state", "history"} {
		t.Run("failure="+broken, func(t *testing.T) {
			db, err := openJobs(filepath.Join(t.TempDir(), "jobs.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = db.Close() })
			var trigger string
			switch broken {
			case "state":
				trigger = `CREATE TRIGGER reject_state BEFORE UPDATE OF status ON siui_jobs BEGIN SELECT RAISE(FAIL, 'test failure'); END`
			case "history":
				trigger = `CREATE TRIGGER reject_history BEFORE UPDATE OF completed_at ON siui_history_outbox BEGIN SELECT RAISE(FAIL, 'test failure'); END`
			}
			if trigger != "" {
				if _, err := db.Exec(trigger); err != nil {
					t.Fatal(err)
				}
			}
			rt := &queueLogRuntime{}
			ready := make(chan struct{})
			close(ready)
			m := &Module{db: db, rt: rt, guard: testGuard{}, ready: ready, queue: make(chan work), cfg: settings{Username: "test", Thumbprint: "test", Licence: "test"}}
			body, err := json.Marshal(map[string]string{"operation_id": "queue-test", "xml": testXML})
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest("POST", "/api/siui/validations", strings.NewReader(string(body)))
			req.Header.Set("Authorization", "test-local-session")
			req.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			m.handle(response, req)
			if response.Code != 503 || !strings.Contains(response.Body.String(), "local queue full; nothing sent to CNAS") {
				t.Fatalf("unexpected response: %d %s", response.Code, response.Body.String())
			}
			if m.pending != 0 {
				t.Fatal("rejected job marked as pending")
			}
			if broken == "" {
				if len(rt.logs) != 0 {
					t.Fatalf("unexpected logs: %v", rt.logs)
				}
				var status, completed string
				if err := db.QueryRow(`SELECT j.status,h.completed_at FROM siui_jobs j JOIN siui_history_outbox h ON h.call_id=j.id`).Scan(&status, &completed); err != nil {
					t.Fatal(err)
				}
				if status != "failed" || completed == "" {
					t.Fatalf("rejection not persisted: %q %q", status, completed)
				}
			} else if len(rt.logs) != 1 || !strings.Contains(rt.logs[0], "queue rejection "+broken+" persistence failed") {
				t.Fatalf("missing failure diagnostic: %v", rt.logs)
			}
		})
	}
}
