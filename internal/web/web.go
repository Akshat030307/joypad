// Package web searches the internet and reads pages as plain text.
package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
)

const (
	agent    = "Mozilla/5.0 (compatible; Joypad; local model app)"
	maxPage  = 5 << 20
	maxHits  = 8
	duckduck = "https://html.duckduckgo.com/html/"
)

// Hit is one search result.
type Hit struct{ Title, URL, Text string }

// Client finds and reads pages. The zero value searches with DuckDuckGo.
type Client struct {
	// SearXNG is the address of a SearXNG server to search with instead.
	SearXNG string

	local bool // lets tests read from this computer
}

// Engine names where searches are sent.
func (c *Client) Engine() string {
	if c.SearXNG == "" {
		return "DuckDuckGo"
	}
	if u, err := url.Parse(c.SearXNG); err == nil && u.Host != "" {
		return u.Host
	}
	return c.SearXNG
}

// private lists what netip does not already call private.
var private = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"), // carrier networks, and Tailscale
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"), // IPv4 inside IPv6
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2002::/16"),
}

func public(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	for _, p := range private {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

var errPrivate = errors.New("that address is on this computer or a private network, which web pages may not be read from")

// http returns a client. With guard, every connection is checked after the name
// was looked up, so neither a redirect nor a DNS trick reaches a private address.
func (c *Client) http(guard bool) *http.Client {
	d := &net.Dialer{Timeout: 10 * time.Second}
	if guard && !c.local {
		d.Control = func(_, addr string, _ syscall.RawConn) error {
			if a, err := netip.ParseAddrPort(addr); err != nil || !public(a.Addr()) {
				return errPrivate
			}
			return nil
		}
	}
	return &http.Client{Timeout: 25 * time.Second, Transport: &http.Transport{DialContext: d.DialContext, TLSHandshakeTimeout: 10 * time.Second, DisableKeepAlives: true, ForceAttemptHTTP2: true}}
}

func (c *Client) get(ctx context.Context, to string, guard bool) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", to, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", agent)
	req.Header.Set("Accept", "text/html,text/plain,application/json;q=0.9,*/*;q=0.5")
	req.Header.Set("Accept-Language", "en,*;q=0.5")
	resp, err := c.http(guard).Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, errPrivate) {
			return nil, errPrivate
		}
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err // the address is long and already known
		}
		return nil, fmt.Errorf("could not connect: %w", err)
	}
	return resp, nil
}

// Search returns the best results for q.
func (c *Client) Search(ctx context.Context, q string) ([]Hit, error) {
	if c.SearXNG != "" {
		return c.searx(ctx, q)
	}
	resp, err := c.get(ctx, duckduck+"?"+url.Values{"q": {q}}.Encode(), true)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	doc, err := html.Parse(io.LimitReader(resp.Body, maxPage))
	if err != nil {
		return nil, err
	}
	hits := duckHits(doc)
	if len(hits) == 0 && resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("DuckDuckGo refused the search (status %d). It does that after many searches in a short time; try again in a few minutes", resp.StatusCode)
	}
	return hits, nil
}

func duckHits(doc *html.Node) (out []Hit) {
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if hasClass(n, "result") && !hasClass(n, "result--ad") {
			var h Hit
			for m := range n.Descendants() {
				switch {
				case hasClass(m, "result__a"):
					h.Title, h.URL = line(m), target(attr(m, "href"))
				case hasClass(m, "result__snippet"):
					h.Text = line(m)
				}
			}
			if h.URL != "" && len(out) < maxHits {
				out = append(out, h)
			}
			return
		}
		for m := range n.ChildNodes() {
			walk(m)
		}
	}
	walk(doc)
	return
}

// target undoes DuckDuckGo's redirect links, and drops its advertisements.
func target(href string) string {
	if strings.HasPrefix(href, "//") {
		href = "https:" + href
	}
	u, err := url.Parse(href)
	if err != nil {
		return ""
	}
	if strings.HasSuffix(u.Host, "duckduckgo.com") {
		if u, err = url.Parse(u.Query().Get("uddg")); err != nil || strings.HasSuffix(u.Host, "duckduckgo.com") {
			return ""
		}
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	return u.String()
}

func (c *Client) searx(ctx context.Context, q string) ([]Hit, error) {
	resp, err := c.get(ctx, strings.TrimRight(c.SearXNG, "/")+"/search?"+url.Values{"q": {q}, "format": {"json"}}.Encode(), false)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", c.Engine(), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %s; its settings must allow the json format", c.Engine(), resp.Status)
	}
	var r struct {
		Results []struct{ Title, URL, Content string }
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxPage)).Decode(&r); err != nil {
		return nil, fmt.Errorf("%s did not answer with search results: %w", c.Engine(), err)
	}
	var out []Hit
	for _, x := range r.Results[:min(maxHits, len(r.Results))] {
		out = append(out, Hit{oneLine(x.Title), x.URL, oneLine(x.Content)})
	}
	return out, nil
}

// Parse checks an address a page is to be read from.
func Parse(s string) (*url.URL, error) {
	s = strings.TrimSpace(s)
	if s != "" && !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" || u.Scheme != "http" && u.Scheme != "https" {
		return nil, errors.New("url must be a full web address, such as https://example.com/page")
	}
	if u.User != nil {
		return nil, errors.New("web addresses with a user name or password are not allowed")
	}
	u.Fragment = ""
	return u, nil
}

// Read returns the title and text of a page.
func (c *Client) Read(ctx context.Context, u *url.URL) (title, text string, err error) {
	resp, err := c.get(ctx, u.String(), true)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("the site answered %s", resp.Status)
	}
	body := io.LimitReader(resp.Body, maxPage)
	kind, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	r, err := charset.NewReader(body, resp.Header.Get("Content-Type"))
	if err == io.EOF {
		return "", "", errors.New("the page is empty")
	}
	if err != nil {
		return "", "", err
	}
	switch {
	case kind == "" || kind == "text/html" || kind == "application/xhtml+xml":
		doc, err := html.Parse(r)
		if err != nil {
			return "", "", fmt.Errorf("could not read the page: %w", err)
		}
		title, text = extract(doc)
		if len(text) < 80 {
			text += "\n[This page has almost no text. It may only work in a browser.]"
		}
		return title, text, nil
	case strings.HasPrefix(kind, "text/") || strings.HasSuffix(kind, "json") || strings.HasSuffix(kind, "xml"):
		b, err := io.ReadAll(r)
		return "", strings.ToValidUTF8(string(b), "�"), err
	}
	return "", "", fmt.Errorf("this is not a page but a file of type %s", kind)
}
