package wisemedcron

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"regexp"

	"strings"
	"sync"
	"time"
)

const responseLimit = 256 << 10

var refPattern = regexp.MustCompile(`\{\{\s*(input\.[A-Za-z0-9_.-]+|steps\.[A-Za-z0-9_-]+\.(?:response|json\.[A-Za-z0-9_.-]+))\s*\}\}`)

func resolve(text string, j Job, st Step, escape bool) (string, error) {
	var err error
	out := refPattern.ReplaceAllStringFunc(text, func(ref string) string {
		p := strings.Split(strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(ref, "{{"), "}}")), ".")
		var v any
		var path []string
		if p[0] == "input" {
			v = j.Input
			path = p[1:]
		} else {
			allowed := false
			for _, d := range st.DependsOn {
				if d == p[1] {
					allowed = true
				}
			}
			if !allowed {
				err = fmt.Errorf("reference must name a direct dependency: %s", ref)
				return ""
			}
			for _, s := range j.Steps {
				if s.ID == p[1] {
					if p[2] == "response" {
						v = s.Response
					} else {
						if e := json.Unmarshal([]byte(s.Response), &v); e != nil {
							err = e
						}
						path = p[3:]
					}
				}
			}
		}
		for _, key := range path {
			m, ok := v.(map[string]any)
			if !ok {
				err = fmt.Errorf("invalid reference %s", ref)
				return ""
			}
			v, ok = m[key]
			if !ok {
				err = fmt.Errorf("missing reference %s", ref)
				return ""
			}
		}
		var value string
		if s, ok := v.(string); ok {
			value = s
		} else {
			b, _ := json.Marshal(v)
			value = string(b)
		}
		if escape {
			return url.QueryEscape(value)
		}
		return value
	})
	if strings.Contains(out, "{{") {
		return "", fmt.Errorf("unresolved template")
	}
	return out, err
}

type limitedBuffer struct {
	mu        sync.Mutex
	b         bytes.Buffer
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	remaining := responseLimit - b.b.Len()
	if len(p) > remaining {
		p = p[:remaining]
		b.truncated = true
	}
	_, _ = b.b.Write(p)
	return n, nil
}
func (e *Engine) httpClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, CheckRedirect: func(r *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}
}
func (e *Engine) execute(ctx context.Context, j Job, st Step) Step {
	var err error
	var out, stderr limitedBuffer
	switch st.Kind {
	case "http":
		var target, body string
		target, err = resolve(st.Target, j, st, true)
		if err == nil {
			err = e.settings.validateTarget(target)
		}
		if err == nil {
			body, err = resolve(st.Body, j, st, false)
		}
		if err == nil {
			var req *http.Request
			req, err = http.NewRequestWithContext(ctx, st.Method, target, strings.NewReader(body))
			if err == nil {
				for k, v := range st.Headers {
					var value string
					value, err = resolve(v, j, st, false)
					if err != nil {
						break
					}
					req.Header.Set(k, value)
				}
				if err == nil {
					var res *http.Response
					res, err = e.httpClient(time.Duration(st.TimeoutSeconds) * time.Second).Do(req)
					if err == nil {
						st.StatusCode = res.StatusCode
						_, err = io.Copy(&out, io.LimitReader(res.Body, responseLimit+1))
						res.Body.Close()
						if err == nil && (res.StatusCode < 200 || res.StatusCode >= 300) {
							err = fmt.Errorf("HTTP status %d", res.StatusCode)
						}
					}
				}
			}
		}
	case "wisemed":

		if e.wiseAPI == nil || !apiRoute.MatchString(st.Target) || j.Owner != "token:"+j.Client || e.settings.Tokens[j.Client] == "" {
			err = fmt.Errorf("WiseMED API client unavailable")
			break
		}
		requestCtx, cancel := context.WithTimeout(ctx, time.Duration(st.TimeoutSeconds)*time.Second)
		defer cancel()
		st.StatusCode, err = e.wiseAPI.CallScheduledAPI(requestCtx, st.Method, st.Target, st.Params, e.settings.Tokens[j.Client])
	case "php":
		args := []string{e.settings.Scripts[st.Target]}
		for _, arg := range st.Args {
			var value string
			value, err = resolve(arg, j, st, false)
			if err != nil {
				break
			}
			args = append(args, value)
		}
		if err == nil {
			cmd := exec.CommandContext(ctx, e.settings.PHP, args...)
			cmd.WaitDelay = 2 * time.Second
			cmd.Stdout = &out
			cmd.Stderr = &stderr
			err = cmd.Run()
		}
	}
	st.Response = out.b.String()
	st.Stderr = stderr.b.String()
	st.Truncated = out.truncated || stderr.truncated
	st.State = "success"
	if err != nil {
		st.State = "error"
		st.Error = err.Error()
	}
	now := time.Now()
	st.Finished = &now
	return st
}
func (e *Engine) deliver(ctx context.Context, ds []*Delivery, body []byte) error {
	endpoint := e.settings.Channels[ds[0].Channel]
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	ids := []string{}
	for _, d := range ds {
		ids = append(ids, d.ID)
	}
	req.Header.Set("Idempotency-Key", strings.Join(ids, ","))
	if endpoint.Token != "" {
		req.Header.Set("Authorization", "Bearer "+endpoint.Token)
	}
	res, err := e.httpClient(30 * time.Second).Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("notification HTTP %d", res.StatusCode)
	}
	return nil
}
