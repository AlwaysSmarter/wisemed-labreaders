package siuidata

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
)

const protocolCNASURL = "https://cnas.ro/protocoale-terapeutice/"

type protocolSource struct {
	Name     string `json:"filename"`
	URL      string `json:"url,omitempty"`
	Date     string `json:"sourceDate"`
	Hash     string `json:"sha256,omitempty"`
	ETag     string `json:"-"`
	Modified string `json:"-"`
}

var protocolURLMonth = regexp.MustCompile(`/((?:20)\d{2})/(0[1-9]|1[0-2])/`)
var protocolYear = regexp.MustCompile(`\b(20\d{2})\b`)
var protocolVolume = regexp.MustCompile(`(?i)(?:^|[^a-z])(?:a[–_-]c|d[–_-]l|m[–_-]v|n[–_-]v|l[–_-]m|d[–_-]j)(?:[^a-z]|$)`)
var protocolMonths = []string{"ianuarie", "februarie", "martie", "aprilie", "mai", "iunie", "iulie", "august", "septembrie", "octombrie", "noiembrie", "decembrie"}

func protocolSourceDate(label, rawURL string) string {
	label = strings.ToLower(strings.Join(strings.Fields(label), " "))
	if y := protocolYear.FindString(label); y != "" {
		for i, m := range protocolMonths {
			if strings.Contains(label, m) {
				return fmt.Sprintf("%s-%02d-01", y, i+1)
			}
		}
	}
	if v := protocolURLMonth.FindStringSubmatch(rawURL); v != nil {
		return v[1] + "-" + v[2] + "-01"
	}
	return ""
}
func validProtocolURL(u *url.URL) bool {
	return u.Scheme == "https" && (u.Host == "cnas.ro" || u.Host == "www.cnas.ro") && u.User == nil
}
func protocolSources(r io.Reader) ([]protocolSource, error) {
	doc, err := html.Parse(r)
	if err != nil {
		return nil, err
	}
	base, _ := url.Parse(protocolCNASURL)
	var sources []protocolSource
	seen := map[string]bool{}
	var nodeText func(*html.Node) string
	nodeText = func(n *html.Node) string {
		if n.Type == html.TextNode {
			return n.Data
		}
		var b strings.Builder
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			b.WriteString(nodeText(c))
			b.WriteByte(' ')
		}
		return b.String()
	}
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "a" {
			for _, a := range n.Attr {
				if a.Key != "href" {
					continue
				}
				u, e := url.Parse(strings.TrimSpace(a.Val))
				if e != nil {
					continue
				}
				u = base.ResolveReference(u)
				u.Fragment = ""
				if !validProtocolURL(u) || !strings.EqualFold(path.Ext(u.Path), ".pdf") || seen[u.String()] {
					continue
				}
				date := protocolSourceDate(nodeText(n), u.Path)
				if date == "" {
					continue
				}
				seen[u.String()] = true
				sources = append(sources, protocolSource{Name: path.Base(u.Path), URL: u.String(), Date: date})
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	// The latest complete volume set plus subsequent supplements. Do not select
	// only the newest index: CNAS also publishes index-only updates between sets.
	baseline, latest := "", ""
	for _, s := range sources {
		if s.Date > latest {
			latest = s.Date
		}
		if protocolVolume.MatchString(s.Name) && s.Date > baseline {
			baseline = s.Date
		}
	}
	if baseline == "" {
		baseline = latest
	}
	var out []protocolSource
	for _, s := range sources {
		if s.Date >= baseline {
			out = append(out, s)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Date < out[j].Date })
	if len(out) == 0 {
		return nil, errors.New("no dated CNAS PDF links found")
	}
	if len(out) > 40 {
		return nil, errors.New("too many CNAS PDFs in current release")
	}
	return out, nil
}
func protocolHTTPClient() *http.Client {
	return &http.Client{Timeout: 5 * time.Minute, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) >= 5 || !validProtocolURL(r.URL) {
			return errors.New("CNAS redirect rejected")
		}
		return nil
	}}
}
func protocolFetch(ctx context.Context, client *http.Client, rawURL, etag, modified string) (*http.Response, error) {
	u, e := url.Parse(rawURL)
	if e != nil || !validProtocolURL(u) {
		return nil, errors.New("only HTTPS CNAS URLs are supported")
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if e != nil {
		return nil, e
	}
	req.Header.Set("User-Agent", "WiseMED-SIUI-Data/1.0 (therapeutic protocol importer)")
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	if modified != "" {
		req.Header.Set("If-Modified-Since", modified)
	}
	resp, e := client.Do(req)
	if e != nil {
		return nil, e
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNotModified {
		resp.Body.Close()
		return nil, fmt.Errorf("CNAS returned HTTP %d", resp.StatusCode)
	}
	return resp, nil
}
func validProtocolDate(s string) bool {
	d, e := time.Parse("2006-01-02", s)
	return e == nil && d.Year() >= 2000 && d.Year() <= time.Now().Year()+1
}
func protocolPageInt(s string, def int) int {
	n, e := strconv.Atoi(s)
	if e != nil || n < 0 {
		return def
	}
	return n
}
