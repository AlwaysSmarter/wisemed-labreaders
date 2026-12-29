package wisemedapi

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// CallScheduledAPI uses only the configured login server. A job cannot
// select the recipient of a signed request or inherit a browser login token.
func (m *Module) CallScheduledAPI(ctx context.Context, method, route string, payload []byte, clientToken string) (int, error) {
	return callScheduledAPI(ctx, m.Settings(), http.DefaultTransport, method, route, payload, clientToken)
}

func callScheduledAPI(ctx context.Context, settings map[string]string, transport http.RoundTripper, method, route string, payload []byte, clientToken string) (int, error) {
	target, err := makeURLFromSettings(settings, route)
	u, parseErr := url.Parse(target)
	if err != nil || parseErr != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || !strings.HasPrefix(route, "/") || len(clientToken) < 32 {
		return 0, errors.New("invalid WiseMED HTTPS API configuration")
	}
	jwt, err := createJWTForSettings(map[string]string{"cfg_wisemed_key": settings["cfg_wisemed_key"]}, "WiseMED-Cron")
	if err != nil {
		return 0, err
	}
	// Bind this client to its own WiseMED installation even on a shared scheduler.
	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, []byte(clientToken))
	fmt.Fprintf(mac, "%s\n%s\n%s\n", method, route, stamp)
	mac.Write(payload)
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(payload))
	if err != nil {
		return 0, errors.New("invalid WiseMED request")
	}
	req.Header.Set("X-Cron-Timestamp", stamp)
	req.Header.Set("X-Cron-Proof", hex.EncodeToString(mac.Sum(nil)))
	req.Header.Set("Authorization", "Bearer "+jwt)
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return 0, errors.New("WiseMED API connection failed")
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return res.StatusCode, errors.New("WiseMED API HTTP " + strconv.Itoa(res.StatusCode))
	}
	var result struct {
		OK bool `json:"ok"`
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 4096))
	if err != nil || json.Unmarshal(raw, &result) != nil || !result.OK {
		return res.StatusCode, errors.New("WiseMED API not confirmed")
	}
	return res.StatusCode, nil
}
