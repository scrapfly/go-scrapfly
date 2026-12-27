package scrapfly

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// redirectServers starts an API that answers 302 to a second server, on another host name, which counts the requests
// it gets and those with a Referer.
func redirectServers(t *testing.T, tls bool) (client *Client, requests, referred *atomic.Int32) {
	t.Helper()
	requests, referred = &atomic.Int32{}, &atomic.Int32{}
	start := func(handler http.HandlerFunc) *httptest.Server {
		server := httptest.NewUnstartedServer(handler)
		if tls {
			server.StartTLS()
		} else {
			server.Start()
		}
		t.Cleanup(server.Close)
		return server
	}
	site := start(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Referer() != "" {
			referred.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
	})
	location := strings.Replace(site.URL, "127.0.0.1", "localhost", 1) + "/next"
	api := start(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", location)
		w.WriteHeader(http.StatusFound)
	})
	client, err := NewWithHost("__API_KEY__", api.URL, false)
	if err != nil {
		t.Fatal(err)
	}
	return client, requests, referred
}

// scrapeHead returns the status and the Location that a HEAD scrape ends on.
func scrapeHead(c *Client) (int, string, error) {
	result, err := c.Scrape(&ScrapeConfig{URL: "https://web-scraping.dev/", Method: HttpMethodHead})
	if err != nil {
		return 0, "", err
	}
	location, _ := result.Result.ResponseHeaders["location"].(string)
	return result.Result.StatusCode, location, nil
}

// scrapeProxified returns a call for the status and the Location that a proxified scrape ends on.
func scrapeProxified(method HttpMethod, body string) func(*Client) (int, string, error) {
	return func(c *Client) (int, string, error) {
		resp, err := c.ScrapeProxified(&ScrapeConfig{URL: "https://web-scraping.dev/", Method: method, Body: body})
		if err != nil {
			return 0, "", err
		}
		return resp.StatusCode, resp.Header.Get("Location"), resp.Body.Close()
	}
}

// TestScrapeRedirect: the redirect of the scraped page is the answer, and its address is not requested.
func TestScrapeRedirect(t *testing.T) {
	calls := []struct {
		name string
		call func(*Client) (int, string, error)
	}{{"head", scrapeHead}, {"proxified", scrapeProxified(HttpMethodPost, "a=b")}}
	for scheme, tls := range map[string]bool{"http": false, "https": true} {
		for _, tc := range calls {
			t.Run(scheme+" "+tc.name, func(t *testing.T) {
				client, requests, referred := redirectServers(t, tls)

				status, _, err := tc.call(client)

				if err != nil || status != http.StatusFound {
					t.Errorf("status %d, error %v, want 302", status, err)
				}
				if requests.Load() != 0 || referred.Load() != 0 {
					t.Errorf("%d requests to the redirect, %d with a Referer, want none", requests.Load(), referred.Load())
				}
			})
		}
	}
}

// TestFollowedRedirect: a redirect that a call follows has no Referer, and the caller's CheckRedirect still decides.
func TestFollowedRedirect(t *testing.T) {
	for scheme, tls := range map[string]bool{"http": false, "https": true} {
		t.Run(scheme, func(t *testing.T) {
			client, requests, referred := redirectServers(t, tls)

			if _, err := client.Account(); err != nil {
				t.Fatal(err)
			}

			if requests.Load() != 1 || referred.Load() != 0 {
				t.Errorf("%d requests to the redirect, %d with a Referer, want 1 and 0", requests.Load(), referred.Load())
			}

			client.HTTPClient().CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

			_, _ = client.Account()

			if requests.Load() != 1 {
				t.Error("the caller's CheckRedirect was not asked")
			}
		})
	}
}

func TestRedirectLimit(t *testing.T) {
	var requests atomic.Int32
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.Redirect(w, r, "/again", http.StatusFound)
	})

	if _, err := client.Account(); err == nil {
		t.Error("no error for an endless redirect")
	}

	if got := requests.Load(); got != 10 {
		t.Errorf("%d requests, want 10", got)
	}
}

// TestScrapeRedirectWithCallerClient: a client given to SetHTTPClient follows no redirect of the scraped page either, and is
// left as the caller made it.
func TestScrapeRedirectWithCallerClient(t *testing.T) {
	client, requests, referred := redirectServers(t, false)
	asked := false
	given := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		asked = true
		return nil
	}}
	client.SetHTTPClient(given)

	result, err := client.Scrape(&ScrapeConfig{URL: "https://web-scraping.dev/", Method: "HEAD"})

	if err != nil || result.Result.StatusCode != http.StatusFound || requests.Load() != 0 {
		t.Errorf("result %+v, error %v, %d requests to the redirect, want 302 and none", result, err, requests.Load())
	}

	_, _ = client.Account()

	if !asked || requests.Load() != 1 || client.HTTPClient() != given {
		t.Errorf("CheckRedirect asked %t, %d requests, want the caller's client and policy for another call", asked, requests.Load())
	}
	if referred.Load() != 0 {
		t.Error("the redirect that CheckRedirect allowed has a Referer")
	}
}

// TestScrapeStatus: a HEAD scrape has the page's own 2xx or 3xx as its result, any other scrape needs a 200. Each is
// sent once, whatever the Location.
func TestScrapeStatus(t *testing.T) {
	for _, tc := range []struct {
		method   HttpMethod
		status   int
		location string
		result   bool
	}{
		{HttpMethodHead, 204, "", true},
		{HttpMethodHead, 302, "/a%zz", true},
		{HttpMethodHead, 308, "", true},
		{HttpMethodHead, 404, "", false},
		{HttpMethodGet, 302, "/next", false},
		{HttpMethodGet, 204, "", false},
	} {
		t.Run(fmt.Sprintf("%s %d %s", tc.method, tc.status, tc.location), func(t *testing.T) {
			var requests atomic.Int32
			client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if tc.location != "" {
					w.Header().Set("Location", tc.location)
				}
				w.WriteHeader(tc.status)
			})

			result, err := client.Scrape(&ScrapeConfig{URL: "https://web-scraping.dev/", Method: tc.method})

			if tc.result {
				if err != nil || result.Result.StatusCode != tc.status {
					t.Fatalf("result %+v, error %v, want %d", result, err, tc.status)
				}
				if got, _ := result.Result.ResponseHeaders["location"].(string); got != tc.location {
					t.Errorf("location %q, want %q", got, tc.location)
				}
			} else {
				var apiErr *APIError
				if !errors.As(err, &apiErr) || apiErr.HTTPStatusCode != tc.status {
					t.Errorf("error %v, want an APIError of %d", err, tc.status)
				}
			}
			if requests.Load() != 1 {
				t.Errorf("%d requests, want 1", requests.Load())
			}
		})
	}
}

// TestScrapeProxifiedLocation: the page's Location is returned as the page wrote it.
func TestScrapeProxifiedLocation(t *testing.T) {
	for _, location := range []string{"/next", "/a%zz", "http://[bad"} {
		client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", location)
			w.WriteHeader(http.StatusMovedPermanently)
		})

		resp, err := client.ScrapeProxified(&ScrapeConfig{URL: "https://web-scraping.dev/"})
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()

		if got := resp.Header.Get("Location"); resp.StatusCode != http.StatusMovedPermanently || got != location {
			t.Errorf("status %d, location %q, want 301 and %q", resp.StatusCode, got, location)
		}
	}
}
