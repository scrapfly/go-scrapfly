package scrapfly

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// requestKey returns the API key a request signs in with.
func requestKey(r *http.Request) string {
	return strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
}

// recordRequests returns a client of a server that refuses every request, and the requests it got.
func recordRequests(t *testing.T) (*Client, func() []*http.Request) {
	t.Helper()
	var mu sync.Mutex
	var seen []*http.Request
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, r)
		w.WriteHeader(http.StatusBadRequest)
	})
	client.SetCloudBrowserHost(client.host)
	return client, func() []*http.Request {
		mu.Lock()
		defer mu.Unlock()
		return seen
	}
}

// TestKeyInHeader: each call sends the key in its header, and not in its address.
func TestKeyInHeader(t *testing.T) {
	extension := filepath.Join(t.TempDir(), "extension.zip")
	if err := os.WriteFile(extension, []byte("zip"), 0o600); err != nil {
		t.Fatal(err)
	}
	const page = "https://web-scraping.dev/product/1"
	item := map[string]interface{}{"name": "login"}
	target := MonitoringTargetMetricsOptions{Domain: "web-scraping.dev"}
	ignoreEvent := func(CrawlerPromptEvent) error { return nil }

	for name, call := range map[string]func(c *Client){
		"VerifyAPIKey":    func(c *Client) { _, _ = c.VerifyAPIKey() },
		"Account":         func(c *Client) { _, _ = c.Account() },
		"Scrape":          func(c *Client) { _, _ = c.Scrape(&ScrapeConfig{URL: page}) },
		"ScrapeProxified": func(c *Client) { _, _ = c.ScrapeProxified(&ScrapeConfig{URL: page}) },
		"ScrapeBatch":     func(c *Client) { _, _ = c.ScrapeBatch([]*ScrapeConfig{{URL: page, CorrelationID: "1"}}) },
		"large object":    func(c *Client) { _, _, _ = c.handleLargeObjects(c.host+"/scrape/large_object/01", "clob") },
		"Screenshot":      func(c *Client) { _, _ = c.Screenshot(&ScreenshotConfig{URL: page}) },
		"Extract": func(c *Client) {
			_, _ = c.Extract(&ExtractionConfig{Body: []byte("a"), ContentType: "text/html", ExtractionPrompt: "p"})
		},
		"Classify": func(c *Client) {
			_, _ = c.Classify(context.Background(), &ClassifyRequest{URL: page, StatusCode: 200})
		},

		"StartCrawl":        func(c *Client) { _, _ = c.StartCrawl(&CrawlerConfig{URL: page}) },
		"CrawlStatus":       func(c *Client) { _, _ = c.CrawlStatus("id") },
		"CrawlURLs":         func(c *Client) { _, _ = c.CrawlURLs("id", nil) },
		"CrawlContentsJSON": func(c *Client) { _, _ = c.CrawlContentsJSON("id", CrawlerFormatMarkdown, nil) },
		"CrawlContentsBatch": func(c *Client) {
			_, _ = c.CrawlContentsBatch("id", []string{page}, []CrawlerContentFormat{CrawlerFormatMarkdown})
		},
		"CrawlsSearch":         func(c *Client) { _, _ = c.CrawlsSearch([]string{"id"}, "q", nil) },
		"CrawlsPrompt":         func(c *Client) { _ = c.CrawlsPrompt([]string{"id"}, "q", nil, ignoreEvent) },
		"CrawlsExtract":        func(c *Client) { _, _ = c.CrawlsExtract([]string{"id"}, "q", item, nil) },
		"CrawlCancel":          func(c *Client) { _ = c.CrawlCancel("id") },
		"CrawlRefreshNow":      func(c *Client) { _, _ = c.CrawlRefreshNow("id") },
		"CrawlRefreshSettings": func(c *Client) { _, _ = c.CrawlRefreshSettings("id", CrawlRefreshSettings{Enabled: BoolPtr(true)}) },
		"CrawlRefreshHistory":  func(c *Client) { _, _ = c.CrawlRefreshHistory("id", 5) },
		"CrawlArtifact":        func(c *Client) { _, _ = c.CrawlArtifact("id", ArtifactTypeWARC) },

		"GetSchedule":          func(c *Client) { _, _ = c.GetSchedule("id") },
		"ListSchedules":        func(c *Client) { _, _ = c.ListSchedules(nil) },
		"CreateScrapeSchedule": func(c *Client) { _, _ = c.CreateScrapeSchedule(item, nil) },

		"ListAlerts":              func(c *Client) { _, _ = c.ListAlerts(AlertListOptions{}) },
		"CountActiveAlerts":       func(c *Client) { _, _ = c.CountActiveAlerts("") },
		"GetAlert":                func(c *Client) { _, _ = c.GetAlert("id") },
		"ListAlertMetricFamilies": func(c *Client) { _, _ = c.ListAlertMetricFamilies() },
		"GetAlertSeries":          func(c *Client) { _, _ = c.GetAlertSeries("id", 60) },
		"DeleteAlert":             func(c *Client) { _, _ = c.DeleteAlert("id") },

		"GetMonitoringMetrics":           func(c *Client) { _, _ = c.GetMonitoringMetrics(MonitoringMetricsOptions{}) },
		"GetMonitoringTargetMetrics":     func(c *Client) { _, _ = c.GetMonitoringTargetMetrics(target) },
		"GetBrowserMonitoringMetrics":    func(c *Client) { _, _ = c.GetBrowserMonitoringMetrics(CloudBrowserMonitoringOptions{}) },
		"GetBrowserMonitoringTimeseries": func(c *Client) { _, _ = c.GetBrowserMonitoringTimeseries(CloudBrowserMonitoringOptions{}) },

		"CloudBrowserUnblock":         func(c *Client) { _, _ = c.CloudBrowserUnblock(UnblockConfig{URL: page}) },
		"CloudBrowserPlayback":        func(c *Client) { _, _ = c.CloudBrowserPlayback("id") },
		"CloudBrowserVideo":           func(c *Client) { _, _ = c.CloudBrowserVideo("id") },
		"CloudBrowserSessions":        func(c *Client) { _, _ = c.CloudBrowserSessions() },
		"CloudBrowserSession":         func(c *Client) { _, _ = c.CloudBrowserSession("id") },
		"CloudBrowserExtensionList":   func(c *Client) { _, _ = c.CloudBrowserExtensionList() },
		"CloudBrowserExtensionGet":    func(c *Client) { _, _ = c.CloudBrowserExtensionGet("id") },
		"CloudBrowserExtensionUpload": func(c *Client) { _, _ = c.CloudBrowserExtensionUpload(extension) },
		"CloudBrowserExtensionDelete": func(c *Client) { _, _ = c.CloudBrowserExtensionDelete("id") },
		"CloudBrowserVaultCreate":     func(c *Client) { _, _ = c.CloudBrowserVaultCreate("name", "") },
		"CloudBrowserVaultList":       func(c *Client) { _, _ = c.CloudBrowserVaultList() },
		"CloudBrowserVaultGet":        func(c *Client) { _, _ = c.CloudBrowserVaultGet("id") },
		"CloudBrowserVaultUpdate":     func(c *Client) { _, _ = c.CloudBrowserVaultUpdate("id", "name", "") },
		"CloudBrowserVaultDelete":     func(c *Client) { _, _ = c.CloudBrowserVaultDelete("id") },
		"CloudBrowserVaultRotate":     func(c *Client) { _, _ = c.CloudBrowserVaultRotate("id", "vault-key") },
		"CloudBrowserVaultItemList":   func(c *Client) { _, _ = c.CloudBrowserVaultItemList("id") },
		"CloudBrowserVaultItemCreate": func(c *Client) { _, _ = c.CloudBrowserVaultItemCreate("id", "vault-key", item) },
		"CloudBrowserVaultItemUpdate": func(c *Client) { _, _ = c.CloudBrowserVaultItemUpdate("id", "item", "vault-key", item) },
		"CloudBrowserVaultItemDelete": func(c *Client) { _, _ = c.CloudBrowserVaultItemDelete("id", "item") },
		"CloudBrowserVaultServiceLink": func(c *Client) {
			_, _ = c.CloudBrowserVaultServiceLink("id", "vault-key", LinkedServiceOnePassword, "token", item)
		},
		"CloudBrowserVaultServiceUpdate": func(c *Client) { _, _ = c.CloudBrowserVaultServiceUpdate("id", "vault-key", "token", item) },
		"CloudBrowserVaultServiceUnlink": func(c *Client) { _, _ = c.CloudBrowserVaultServiceUnlink("id", true) },
		"CloudBrowserVaultServiceSync":   func(c *Client) { _, _ = c.CloudBrowserVaultServiceSync("id", "vault-key") },
		"CloudBrowserVaultServiceTest": func(c *Client) {
			_, _ = c.CloudBrowserVaultServiceTest("id", "vault-key", LinkedServiceOnePassword, "token")
		},
	} {
		t.Run(name, func(t *testing.T) {
			client, requests := recordRequests(t)

			call(client)

			seen := requests()
			if len(seen) != 1 {
				t.Fatalf("%d requests, want 1", len(seen))
			}
			if got := seen[0].Header.Values("Authorization"); len(got) != 1 || got[0] != "Bearer "+client.APIKey() {
				t.Errorf("Authorization = %q", got)
			}
			if strings.Contains(seen[0].RequestURI, client.APIKey()) || strings.Contains(seen[0].RequestURI, "key=") {
				t.Errorf("the address holds the key: %s", seen[0].RequestURI)
			}
		})
	}
}

// TestScrapeAuthorizationHeader: the Authorization of a scraped page travels in the parameters, beside the key's header.
func TestScrapeAuthorizationHeader(t *testing.T) {
	for name, scrape := range map[string]func(c *Client, config *ScrapeConfig){
		"Scrape":          func(c *Client, config *ScrapeConfig) { _, _ = c.Scrape(config) },
		"ScrapeProxified": func(c *Client, config *ScrapeConfig) { _, _ = c.ScrapeProxified(config) },
	} {
		t.Run(name, func(t *testing.T) {
			client, requests := recordRequests(t)

			scrape(client, &ScrapeConfig{
				URL: "https://web-scraping.dev/product/1", Headers: map[string]string{"authorization": "Bearer page-token"},
			})

			seen := requests()
			if len(seen) != 1 {
				t.Fatalf("%d requests, want 1", len(seen))
			}
			if got := seen[0].Header.Values("Authorization"); len(got) != 1 || got[0] != "Bearer "+client.APIKey() {
				t.Errorf("Authorization = %q", got)
			}
			if got := seen[0].URL.Query().Get("headers[authorization]"); got != "Bearer page-token" {
				t.Errorf("headers[authorization] = %q, in %v", got, seen[0].URL.Query())
			}
		})
	}
}

// TestHostUserKeepsAuthorization: the user of the host's address signs in to it, and the key stays in the query.
func TestHostUserKeepsAuthorization(t *testing.T) {
	client, requests := recordRequests(t)
	host, err := url.Parse(client.host)
	if err != nil {
		t.Fatal(err)
	}
	host.User = url.UserPassword("user", "secret")
	client.host = host.String()

	_, _ = client.GetAlertSeries("id", 60)

	seen := requests()
	if len(seen) != 1 {
		t.Fatalf("%d requests, want 1", len(seen))
	}
	if user, password, _ := seen[0].BasicAuth(); user != "user" || password != "secret" {
		t.Errorf("signed in as %q", seen[0].Header.Get("Authorization"))
	}
	if query := seen[0].URL.Query(); query.Get("key") != client.APIKey() || query.Get("range_minutes") != "60" {
		t.Errorf("query = %v", query)
	}
}

// roundTripper is a transport of the caller's own.
type roundTripper func(*http.Request) (*http.Response, error)

func (send roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return send(r) }

// TestKeyTransport: the key is in the header through net/http's transport, and in the query through any other, whose own
// Authorization is sent.
func TestKeyTransport(t *testing.T) {
	plain := http.DefaultTransport
	forward := roundTripper(func(r *http.Request) (*http.Response, error) { return plain.RoundTrip(r) })
	signIn := roundTripper(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.Header.Set("Authorization", "Bearer gateway-token")
		return plain.RoundTrip(r)
	})

	for name, tc := range map[string]struct {
		transport, byDefault http.RoundTripper
		query, authorization string
	}{
		"none":                 {nil, plain, "", "Bearer __API_KEY__"},
		"http.Transport":       {&http.Transport{}, plain, "", "Bearer __API_KEY__"},
		"sets nothing":         {forward, plain, "__API_KEY__", ""},
		"signs in":             {signIn, plain, "__API_KEY__", "Bearer gateway-token"},
		"DefaultTransport set": {nil, signIn, "__API_KEY__", "Bearer gateway-token"},
	} {
		t.Run(name, func(t *testing.T) {
			client, requests := recordRequests(t)
			client.SetHTTPClient(&http.Client{})
			client.HTTPClient().Transport = tc.transport
			http.DefaultTransport = tc.byDefault
			t.Cleanup(func() { http.DefaultTransport = plain })

			_, _ = client.Account()

			seen := requests()
			if len(seen) != 1 {
				t.Fatalf("%d requests, want 1", len(seen))
			}
			if got := seen[0].URL.Query().Get("key"); got != tc.query {
				t.Errorf("key = %q in the query, want %q", got, tc.query)
			}
			if got := seen[0].Header.Get("Authorization"); got != tc.authorization {
				t.Errorf("Authorization = %q, want %q", got, tc.authorization)
			}
		})
	}
}

// TestKeyRedirect: the key follows a redirect to the same host, and no other.
func TestKeyRedirect(t *testing.T) {
	for name, tc := range map[string]struct {
		host string
		kept bool
	}{
		"same host":  {"127.0.0.1", true},
		"other host": {"localhost", false},
	} {
		t.Run(name, func(t *testing.T) {
			var got []string
			client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/account" {
					http.Redirect(w, r, strings.Replace("http://"+r.Host+"/moved", "127.0.0.1", tc.host, 1), http.StatusFound)
					return
				}
				got = append(got, requestKey(r))
			})
			want := ""
			if tc.kept {
				want = client.APIKey()
			}

			_, err := client.VerifyAPIKey()

			if err != nil || len(got) != 1 || got[0] != want {
				t.Errorf("the redirect got the keys %q, want one %q (%v)", got, want, err)
			}
		})
	}
}
