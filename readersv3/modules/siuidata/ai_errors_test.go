package siuidata

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAIHTTPError(t *testing.T) {
	cfg := defaultSettings()
	cfg.AIAPIKey = "secret-test-key"
	res := &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(`{"error":{"code":"model_not_found","message":"Missing model secret-test-key sk-other-secret"}}`))}
	msg := aiHTTPError(res, cfg).Error()
	if !strings.Contains(msg, "model_not_found") || !strings.Contains(msg, cfg.AIModel) || strings.Contains(msg, cfg.AIAPIKey) || strings.Contains(msg, "sk-other") {
		t.Fatal(msg)
	}
	res.Body = io.NopCloser(strings.NewReader("<html>private proxy output</html>"))
	if strings.Contains(aiHTTPError(res, cfg).Error(), "private proxy") {
		t.Fatal("raw response exposed")
	}
}
func TestPriceAIReasoning(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body["reasoning_effort"] != "low" || body["model"] != "gpt-6.1-terra" {
			t.Errorf("unexpected model/effort: %v / %v", body["model"], body["reasoning_effort"])
		}
		w.WriteHeader(404)
		io.WriteString(w, `{"error":{"code":"model_not_found","message":"test"}}`)
	}))
	defer srv.Close()
	p := openAIPriceProvider{srv.Client(), srv.URL}
	_, _, err := p.ProposePrice(context.Background(), defaultSettings(), "test", "", nil)
	if err == nil || !strings.Contains(err.Error(), "model_not_found") {
		t.Fatal(err)
	}
}

type priceBlockingAI struct{ started chan struct{} }

func (p priceBlockingAI) ProposePrice(ctx context.Context, _ settings, _ string, _ string, _ []priceService) (priceProposal, int64, error) {
	close(p.started)
	<-ctx.Done()
	return priceProposal{}, 0, ctx.Err()
}
func TestPriceCancellationPreservesResults(t *testing.T) {
	j := priceTestJob(t)
	j.State = "running"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ai := priceBlockingAI{make(chan struct{})}
	m := &Module{priceAI: ai, running: 1}
	m.workWG.Add(1)
	cfg := defaultSettings()
	cfg.AIWorkers = 1
	done := make(chan struct{})
	go func() { m.runPriceMatch(ctx, j, cfg); close(done) }()
	<-ai.started
	cancel()
	<-done
	if j.State != "cancelled" || j.Processed != 1 || j.Rows[0].Code != "1C" {
		t.Fatalf("state=%s processed=%d code=%s", j.State, j.Processed, j.Rows[0].Code)
	}
}
