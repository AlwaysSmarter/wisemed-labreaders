package siui

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

const tokenHelperMessageLimit = 128 << 20

type tokenHelperRequest struct {
	Operation   string
	Config      settings
	PIN         []byte
	ProbeKey    bool
	Method, URL string
	Headers     http.Header
	Data        []byte
}
type tokenHelperResponse struct {
	Certificates []Certificate
	Status       int
	Headers      http.Header
	Data         []byte
	Outcome      pinOutcome
	BeforeSend   bool
	TimedOut     bool
	Error        string
}

// A bounded JSON frame prevents an unresponsive or corrupt worker from growing
// the service's memory without limit. The connection carries one operation only.
func readTokenHelperMessage(r io.Reader, value any) error {
	return json.NewDecoder(io.LimitReader(r, tokenHelperMessageLimit)).Decode(value)
}
func writeTokenHelperMessage(w io.Writer, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	defer clear(data)
	if len(data) >= tokenHelperMessageLimit {
		return fmt.Errorf("token helper message exceeds size limit")
	}
	_, err = w.Write(append(data, '\n'))
	return err
}
