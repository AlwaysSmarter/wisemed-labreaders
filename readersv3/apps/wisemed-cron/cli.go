package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// CLI credentials stay in the environment, not process arguments or shell history.
func runCLI() bool {
	if len(os.Args) < 2 || os.Args[1] != "ctl" {
		return false
	}
	if err := control(os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	return true
}
func control(args []string) error {
	if len(args) == 0 {
		fmt.Println("WiseMED Cron CLI: jobs | get ID | add FILE.json | cancel ID | postpone ID RFC3339 | stats | notifications | audit | exit")
		scanner := bufio.NewScanner(os.Stdin)
		for {
			fmt.Print("cron> ")
			if !scanner.Scan() {
				return scanner.Err()
			}
			fields := strings.Fields(scanner.Text())
			if len(fields) == 0 {
				continue
			}
			if fields[0] == "exit" || fields[0] == "quit" {
				return nil
			}
			if err := control(fields); err != nil {
				fmt.Fprintln(os.Stderr, err)
			}
		}
	}
	path := args[0]
	method := "GET"
	var body []byte
	switch path {
	case "jobs", "stats", "notifications", "audit":
		if len(args) != 1 {
			return fmt.Errorf("unexpected arguments")
		}
	case "get", "cancel", "postpone":
		if len(args) < 2 {
			return fmt.Errorf("job ID required")
		}
		path = "jobs/" + args[1]
		if args[0] != "get" {
			method = "POST"
			path += "/" + args[0]
			body = []byte("{}")
			if args[0] == "postpone" {
				if len(args) != 3 {
					return fmt.Errorf("postpone ID RFC3339")
				}
				at, err := time.Parse(time.RFC3339, args[2])
				if err != nil {
					return err
				}
				body, _ = json.Marshal(map[string]any{"at": at})
			}
		}
	case "add":
		if len(args) != 2 {
			return fmt.Errorf("add FILE.json")
		}
		var err error
		body, err = os.ReadFile(args[1])
		if err != nil {
			return err
		}
		path = "jobs"
		method = "POST"
	default:
		return fmt.Errorf("unknown command %s", args[0])
	}
	base := os.Getenv("WISEMED_CRON_URL")
	if base == "" {
		base = "http://127.0.0.1:19117"
	}
	req, err := http.NewRequest(method, strings.TrimRight(base, "/")+"/api/cron/"+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+os.Getenv("WISEMED_CRON_TOKEN"))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	_, err = io.Copy(os.Stdout, res.Body)
	if err != nil {
		return err
	}
	if res.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", res.StatusCode)
	}
	return nil
}
