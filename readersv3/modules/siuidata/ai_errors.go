package siuidata

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"unicode"
)

var aiSecretPattern = regexp.MustCompile(`(?i)sk-[a-z0-9_*.-]+|Bearer\s+[^\s",;]+`)

// Only expose bounded structured provider errors, never raw proxy/HTML responses.
func aiHTTPError(res *http.Response, cfg settings) error {
	var body struct {
		Error struct {
			Message string
			Code    string
			Param   string
		}
	}
	_ = json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&body)
	clean := func(s string) string {
		if key := diagnosisAPIKey(cfg); key != "" {
			s = strings.ReplaceAll(s, key, "[redactat]")
		}
		s = aiSecretPattern.ReplaceAllString(s, "[redactat]")
		s = strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return ' '
			}
			return r
		}, s)
		r := []rune(s)
		if len(r) > 600 {
			s = string(r[:600]) + "…"
		}
		return s
	}
	hint := "Verificați configurarea AI în Setup."
	switch res.StatusCode {
	case 404:
		hint = "Model inexistent, retras sau inaccesibil proiectului API; verificați modelul în Setup."
	case 401:
		hint = "Cheia API nu este acceptată; verificați cheia în Setup."
	case 403:
		hint = "Proiectul API nu are permisiunea necesară."
	case 429:
		hint = "Limită de cereri sau cotă API depășită; verificați limitele proiectului."
	}
	detail := strings.TrimSpace(strings.Join([]string{body.Error.Code, body.Error.Param, body.Error.Message}, " "))
	return fmt.Errorf("AI HTTP %d · model %s: %s %s", res.StatusCode, clean(cfg.AIModel), hint, clean(detail))
}
