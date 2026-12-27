package scrapfly

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// TestIsHTTPSUpgrade: only the address asked, http become https, is the host's own redirect.
func TestIsHTTPSUpgrade(t *testing.T) {
	const asked = "http://api.web-scraping.dev/scrape?key=a&url=b"
	for name, tc := range map[string]struct {
		asked, location string
		want            bool
	}{
		"https":            {asked, "https://api.web-scraping.dev/scrape?key=a&url=b", true},
		"standard ports":   {"http://api.web-scraping.dev:80/scrape?key=a", "https://api.web-scraping.dev:443/scrape?key=a", true},
		"host case":        {asked, "https://API.web-scraping.dev/scrape?key=a&url=b", true},
		"no location":      {asked, "", false},
		"malformed":        {asked, "https://[bad", false},
		"relative":         {asked, "/scrape?key=a&url=b", false},
		"same scheme":      {asked, asked, false},
		"https to http":    {"https://api.web-scraping.dev/scrape?key=a&url=b", asked, false},
		"https to https":   {"https://api.web-scraping.dev/scrape", "https://api.web-scraping.dev/scrape", false},
		"other host":       {asked, "https://web-scraping.dev/scrape?key=a&url=b", false},
		"path escape":      {asked, "https://api.web-scraping.dev/scr%61pe?key=a&url=b", false},
		"query escape":     {asked, "https://api.web-scraping.dev/scrape?key=%61&url=b", false},
		"other path":       {asked, "https://api.web-scraping.dev/next?key=a&url=b", false},
		"other query":      {asked, "https://api.web-scraping.dev/scrape?key=a", false},
		"fragment":         {asked, "https://api.web-scraping.dev/scrape?key=a&url=b#c", false},
		"user":             {asked, "https://user@api.web-scraping.dev/scrape?key=a&url=b", false},
		"other port":       {asked, "https://api.web-scraping.dev:8443/scrape?key=a&url=b", false},
		"asked other port": {"http://api.web-scraping.dev:8080/scrape", "https://api.web-scraping.dev/scrape", false},
	} {
		t.Run(name, func(t *testing.T) {
			address, err := url.Parse(tc.asked)
			if err != nil {
				t.Fatal(err)
			}

			if got := isHTTPSUpgrade(address, tc.location); got != tc.want {
				t.Errorf("isHTTPSUpgrade(%q, %q) = %t, want %t", tc.asked, tc.location, got, tc.want)
			}
		})
	}
}

// httpsHost is a host that answers its redirect to https on http, then the page's own redirect, or a 200 without one.
type httpsHost struct {
	redirect int
	location string
	seen     []string
}

func (h *httpsHost) RoundTrip(req *http.Request) (*http.Response, error) {
	var body []byte
	if req.Body != nil {
		body, _ = io.ReadAll(req.Body)
	}
	h.seen = append(h.seen, req.Method+" "+req.URL.Scheme+" "+string(body))
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: http.NoBody, Request: req}
	if req.URL.Scheme == "http" {
		to := *req.URL
		to.Scheme = "https"
		resp.StatusCode = h.redirect
		resp.Header.Set("Location", to.String())
	} else if h.location != "" {
		resp.StatusCode = http.StatusFound
		resp.Header.Set("Location", h.location)
	}
	return resp, nil
}

// TestScrapeHTTPSRedirect: a scrape follows its host to https once, with its method and body, and returns the redirect of
// the page, one to its own host too. A redirect that would lose the method or the body is returned.
func TestScrapeHTTPSRedirect(t *testing.T) {
	const page, host = "https://web-scraping.dev/next", "api.web-scraping.dev"
	noFollow := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	for name, tc := range map[string]struct {
		call     func(*Client) (int, string, error)
		redirect int
		location string
		check    func(*http.Request, []*http.Request) error
		status   int
		seen     string
	}{
		"head":             {scrapeHead, 308, page, nil, 302, "HEAD http |HEAD https "},
		"head to host":     {scrapeHead, 308, "https://" + host + "/next", nil, 302, "HEAD http |HEAD https "},
		"head 301":         {scrapeHead, 301, page, nil, 302, "HEAD http |HEAD https "},
		"head no redirect": {scrapeHead, 308, "", nil, 200, "HEAD http |HEAD https "},
		"get 301":          {scrapeProxified(HttpMethodGet, ""), 301, "", nil, 200, "GET http |GET https "},
		"get body 301":     {scrapeProxified(HttpMethodGet, "a=b"), 301, "", nil, 301, "GET http a=b"},
		"post":             {scrapeProxified(HttpMethodPost, "a=b"), 308, page, nil, 302, "POST http a=b|POST https a=b"},
		"post 307":         {scrapeProxified(HttpMethodPost, "a=b"), 307, page, nil, 302, "POST http a=b|POST https a=b"},
		"post to http":     {scrapeProxified(HttpMethodPost, "a=b"), 308, "http://" + host + "/scrape", nil, 302, "POST http a=b|POST https a=b"},
		"post 301":         {scrapeProxified(HttpMethodPost, "a=b"), 301, page, nil, 301, "POST http a=b"},
		"options 302":      {scrapeProxified(HttpMethodOptions, ""), 302, page, nil, 302, "OPTIONS http "},
		"caller's check":   {scrapeHead, 308, page, noFollow, 308, "HEAD http "},
	} {
		t.Run(name, func(t *testing.T) {
			client, err := NewWithHost("__API_KEY__", "http://"+host, true)
			if err != nil {
				t.Fatal(err)
			}
			transport := &httpsHost{redirect: tc.redirect, location: tc.location}
			client.SetHTTPClient(&http.Client{Transport: transport, CheckRedirect: tc.check})

			status, location, err := tc.call(client)

			if err != nil || status != tc.status {
				t.Fatalf("status %d, error %v, want %d", status, err, tc.status)
			}
			if got := strings.Join(transport.seen, "|"); got != tc.seen {
				t.Errorf("requests %q, want %q", got, tc.seen)
			}
			if len(transport.seen) == 2 && location != tc.location {
				t.Errorf("location %q, want %q", location, tc.location)
			}
			if len(transport.seen) == 1 && !strings.HasPrefix(location, "https://"+host+"/scrape?") {
				t.Errorf("location %q, want the host's own", location)
			}
		})
	}
}
