package wisemedapi

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func TestScheduledAPI(t *testing.T) {
	secret := strings.Repeat("c", 32)
	calls := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		raw, _ := io.ReadAll(r.Body)
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte("POST\n/custom/action\n" + r.Header.Get("X-Cron-Timestamp") + "\n" + string(raw)))
		if r.URL.Path != "/v2/custom/action" || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") || r.Header.Get("X-Cron-Proof") != hex.EncodeToString(mac.Sum(nil)) {
			t.Error("invalid signed request")
		}
		if calls == 2 {
			http.Redirect(w, r, "/other", 307)
			return
		}
		io.WriteString(w, `{"ok":true}`)
	}))
	defer server.Close()
	cfg := map[string]string{"cfg_wisemed_protocol": "https", "cfg_wisemed_ip": server.Listener.Addr().(*net.TCPAddr).IP.String(), "cfg_wisemed_port": strconv.Itoa(server.Listener.Addr().(*net.TCPAddr).Port), "cfg_wisemed_path": "/v2", "cfg_wisemed_key": "test-key"}
	run := func() (int, error) {
		return callScheduledAPI(context.Background(), cfg, server.Client().Transport, "POST", "/custom/action", []byte(`{"number":42}`), secret)
	}
	if code, err := run(); err != nil || code != 200 {
		t.Fatal(code, err)
	}
	if code, err := run(); err == nil || code != 307 || calls != 2 {
		t.Fatal(code, err)
	}
	cfg["cfg_wisemed_protocol"] = "http"
	if _, err := run(); err == nil {
		t.Fatal("insecure transport")
	}
}
