package scrapfly

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

// holdUntilTheClientLeaves answers nothing until the client goes away.
func holdUntilTheClientLeaves(w http.ResponseWriter, r *http.Request) {
	select {
	case <-r.Context().Done():
	case <-time.After(10 * time.Second):
	}
}

// failingDial is a transport whose every connection times out before it is made, counted in dials.
func failingDial(dials *atomic.Int32, proxy func(*http.Request) (*url.URL, error)) *http.Transport {
	return &http.Transport{
		Proxy: proxy,
		DialContext: func(_ context.Context, network, _ string) (net.Conn, error) {
			dials.Add(1)
			return nil, &net.OpError{Op: "dial", Net: network, Err: os.ErrDeadlineExceeded}
		},
	}
}

func TestScrapeResend(t *testing.T) {
	cases := []struct {
		name string
		// answer is the server's handler; nil: every dial times out and no connection is made.
		answer  http.HandlerFunc
		proxy   func(*http.Request) (*url.URL, error)
		sends   int32
		timeout bool
		// delays is how many retry delays the scrape waited before it returned.
		delays int
	}{
		{name: "a timeout after the request was sent", answer: holdUntilTheClientLeaves, sends: 1, timeout: true},
		{name: "a dial that times out", sends: 3, timeout: true, delays: 2},
		{name: "a dial of the proxy that times out", proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: "127.0.0.1:1"}), sends: 3, timeout: true, delays: 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var sends atomic.Int32
			client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				sends.Add(1)
				tc.answer(w, r)
			})
			client.HTTPClient().Timeout = 200 * time.Millisecond
			if tc.answer == nil {
				client.HTTPClient().Transport = failingDial(&sends, tc.proxy)
			}

			started := time.Now()

			_, err := client.Scrape(&ScrapeConfig{URL: "https://web-scraping.dev/product/1"})

			if err == nil {
				t.Fatal("the scrape succeeded")
			}
			if got := sends.Load(); got != tc.sends {
				t.Errorf("the scrape was sent %d times, want %d", got, tc.sends)
			}
			if elapsed := time.Since(started); int(elapsed/defaultDelay) != tc.delays {
				t.Errorf("the scrape returned after %s, want %d delays of %s", elapsed, tc.delays, defaultDelay)
			}
			var netErr net.Error
			if timedOut := errors.As(err, &netErr) && netErr.Timeout(); timedOut != tc.timeout {
				t.Errorf("the scrape failed with %v, a timeout: %t, want %t", err, timedOut, tc.timeout)
			}
		})
	}
}

// TestChargedCallResend: a call that is charged is sent once when the connection was made, and returns the API's own
// error; it is sent again when the connection was not.
func TestChargedCallResend(t *testing.T) {
	calls := []struct {
		name string
		call func(*Client) error
	}{
		{"scrape", func(c *Client) error {
			_, err := c.Scrape(&ScrapeConfig{URL: "https://web-scraping.dev/product/1"})
			return err
		}},
		{"screenshot", func(c *Client) error {
			_, err := c.Screenshot(&ScreenshotConfig{URL: "https://web-scraping.dev/product/1"})
			return err
		}},
		{"extract", func(c *Client) error {
			_, err := c.Extract(&ExtractionConfig{Body: []byte("<h1>Product</h1>"), ContentType: "text/html", ExtractionPrompt: "title"})
			return err
		}},
		{"crawls search", func(c *Client) error {
			_, err := c.CrawlsSearch([]string{"crawl-1"}, "product", nil)
			return err
		}},
	}
	for _, tc := range calls {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client, api := newCloudBrowserAPI(t, http.StatusServiceUnavailable, `{"code":"ERR::API::INTERNAL_ERROR","message":"backend unavailable"}`)

			err := tc.call(client)

			var apiErr *APIError
			if !errors.As(err, &apiErr) || apiErr.HTTPStatusCode != http.StatusServiceUnavailable || apiErr.Message != "backend unavailable" {
				t.Errorf("error %T %v, want the *APIError of the answer", err, err)
			}
			if seen := api.requests(); len(seen) != 1 {
				t.Errorf("requests %q, want one", seen)
			}

			client, api = newCloudBrowserAPI(t, closeWithNoAnswer, "")

			if err := tc.call(client); err == nil {
				t.Error("no error for a closed connection")
			}
			if seen := api.requests(); len(seen) != 1 {
				t.Errorf("requests %q for a closed connection, want one", seen)
			}

			var dials atomic.Int32
			client.HTTPClient().Transport = failingDial(&dials, nil)

			if err := tc.call(client); err == nil {
				t.Error("no error for a connection never made")
			}
			if dials.Load() != 3 {
				t.Errorf("%d connections tried, want 3", dials.Load())
			}
		})
	}
}

// TestSOCKSRefusalResend: a charged call that the SOCKS proxy did not connect is sent again.
func TestSOCKSRefusalResend(t *testing.T) {
	t.Parallel()
	client, _ := newCloudBrowserAPI(t, http.StatusOK, "{}")
	var dials atomic.Int32
	client.HTTPClient().Transport = &http.Transport{
		Proxy: http.ProxyURL(&url.URL{Scheme: "socks5", Host: "127.0.0.1:1"}),
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			dials.Add(1)
			// The proxy closes the connection at the greeting.
			ours, theirs := net.Pipe()
			return ours, theirs.Close()
		},
	}

	if _, err := client.Screenshot(&ScreenshotConfig{URL: "https://web-scraping.dev/product/1"}); err == nil {
		t.Fatal("no error")
	}

	if dials.Load() != 3 {
		t.Errorf("%d connections tried, want 3", dials.Load())
	}
}

// TestRedirectToRefusedConnection: a charged call whose followed redirect is refused was sent, so it is not sent again; a
// read is.
func TestRedirectToRefusedConnection(t *testing.T) {
	for name, row := range map[string]struct {
		call  func(*Client) error
		sends int32
	}{
		"screenshot": {func(c *Client) error {
			_, err := c.Screenshot(&ScreenshotConfig{URL: "https://web-scraping.dev/product/1"})
			return err
		}, 1},
		"crawl status": {func(c *Client) error {
			_, err := c.CrawlStatus("crawl-1")
			return err
		}, 3},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var sends atomic.Int32
			client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				sends.Add(1)
				http.Redirect(w, r, "http://127.0.0.1:1/next", http.StatusTemporaryRedirect)
			})

			if err := row.call(client); err == nil {
				t.Fatal("no error")
			}

			if got := sends.Load(); got != row.sends {
				t.Errorf("sent %d times, want %d", got, row.sends)
			}
		})
	}
}

// TestReadResend: a read is sent again after a server error or a closed connection.
func TestReadResend(t *testing.T) {
	for name, status := range map[string]int{"server error": http.StatusBadGateway, "closed connection": closeWithNoAnswer} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client, api := newCloudBrowserAPI(t, status, "{}")

			if _, err := client.CrawlStatus("crawl-1"); err == nil {
				t.Fatal("no error")
			}

			if seen := api.requests(); len(seen) != 3 {
				t.Errorf("requests %q, want 3", seen)
			}
		})
	}
}

// TestCrawlerErrorChain: an error of the crawler is both ErrCrawlerFailed and the *APIError of the answer.
func TestCrawlerErrorChain(t *testing.T) {
	client, _ := newCloudBrowserAPI(t, http.StatusInternalServerError, `{"code":"ERR::CRAWLER::SEARCH_NOT_READY","message":"the index is not ready"}`)

	_, err := client.CrawlsSearch([]string{"crawl-1"}, "product", nil)

	var apiErr *APIError
	if !errors.Is(err, ErrCrawlerFailed) || !errors.As(err, &apiErr) || apiErr.Code != "ERR::CRAWLER::SEARCH_NOT_READY" {
		t.Errorf("error %T %v, want both", err, err)
	}
}
