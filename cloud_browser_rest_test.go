package scrapfly

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// cloudBrowserKey holds characters a query would escape and a header sends as they are.
const cloudBrowserKey = "__API+KEY/1=__"

// closeWithNoAnswer, as the status of newCloudBrowserAPI, closes each connection with no answer.
const closeWithNoAnswer = 0

// cloudBrowserAPI is a Cloud Browser API on 127.0.0.1 answering every request with one status and body, or closing the
// connection with no answer when the status is closeWithNoAnswer; it records each request as
// "METHOD ESCAPED-PATH key=KEY ua=USER-AGENT".
type cloudBrowserAPI struct {
	mu   sync.Mutex
	seen []string
}

func (a *cloudBrowserAPI) requests() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.seen...)
}

func newCloudBrowserAPI(t *testing.T, status int, body string) (*Client, *cloudBrowserAPI) {
	t.Helper()
	api := &cloudBrowserAPI{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api.mu.Lock()
		api.seen = append(api.seen, fmt.Sprintf("%s %s key=%s ua=%s",
			r.Method, r.URL.EscapedPath(), requestKey(r), r.Header.Get("User-Agent")))
		api.mu.Unlock()
		if status == closeWithNoAnswer {
			conn, _, err := http.NewResponseController(w).Hijack()
			if err != nil {
				t.Errorf("hijack: %v", err)
				return
			}
			_ = conn.Close()
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	client, err := NewWithHost(cloudBrowserKey, server.URL, true)
	if err != nil {
		t.Fatal(err)
	}
	client.SetCloudBrowserHost(server.URL)
	return client, api
}

// cloudBrowserCalls holds ids with a space, a slash and a question mark, which the path must escape, and an id of dots
// only that is no dot segment, which the path carries as it is.
var cloudBrowserCalls = []struct {
	name    string
	op      string
	request string
	answer  string
	call    func(*Client) (any, error)
	want    any

	// The call returns nothing of the answer, so an answer it cannot decode is no failure of it.
	readsNoAnswer bool
}{
	{
		name:    "session",
		op:      "session",
		request: "GET /session/checkout%20flow%2F1 key=" + cloudBrowserKey + " ua=Scrapfly-Go-SDK",
		answer: `{"session_id":"checkout flow/1","run_id":"run-1","proxy_pool":"datacenter",` +
			`"start_time":"2026-12-06T10:00:00Z","runtime_ms":4200,"timeout":900,"attached_by":"playwright",` +
			`"attached_at":"2026-12-06T10:00:01Z","env":"LIVE","project":"default","annotations":{"team":"growth"},` +
			`"stop_url":"/run/run-1/stop","mcp_endpoint":"/mcp/run-1","vnc_enabled":true,"rtc_enabled":true,` +
			`"vnc_password":"vnc-secret","rtc_username":"rtc-user","rtc_password":"rtc-secret",` +
			`"bandwidth_up":10,"bandwidth_down":20}`,
		call: func(c *Client) (any, error) { return c.CloudBrowserSession("checkout flow/1") },
		want: &CloudBrowserSession{
			SessionID: "checkout flow/1", RunID: "run-1", ProxyPool: "datacenter",
			StartTime: time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC), RuntimeMs: 4200, Timeout: 900,
			AttachedBy: "playwright", AttachedAt: time.Date(2026, 12, 6, 10, 0, 1, 0, time.UTC), Env: "LIVE",
			Project: "default", Annotations: map[string]string{"team": "growth"}, StopURL: "/run/run-1/stop",
			MCPEndpoint: "/mcp/run-1", VNCEnabled: true, RTCEnabled: true, VNCPassword: "vnc-secret",
			RTCUsername: "rtc-user", RTCPassword: "rtc-secret", BandwidthUp: 10, BandwidthDown: 20,
		},
	},
	{
		name:    "run info",
		op:      "run info",
		request: "GET /run/run%2F1%3Fx/info key=" + cloudBrowserKey + " ua=Scrapfly-Go-SDK",
		answer: `{"run_id":"run/1?x","state":"finished","start_time":"2026-12-06T10:00:00Z",` +
			`"end_time":"2026-12-06T10:00:31Z","runtime_ms":31000,"bandwidth_up":1,"bandwidth_down":2,` +
			`"proxy_pool":"residential","session_id":"checkout flow/1","success":true,` +
			`"api_credits":12,"navigated_urls":["https://web-scraping.dev/products"],"first_url":"https://web-scraping.dev/products"}`,
		call: func(c *Client) (any, error) { return c.CloudBrowserRunInfo("run/1?x") },
		want: &CloudBrowserRunInfo{
			RunID: "run/1?x", State: "finished", StartTime: time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC),
			EndTime: time.Date(2026, 12, 6, 10, 0, 31, 0, time.UTC), RuntimeMs: 31000, BandwidthUp: 1, BandwidthDown: 2,
			ProxyPool: "residential", SessionID: "checkout flow/1", Success: true, APICredits: 12,
			NavigatedURLs: []string{"https://web-scraping.dev/products"}, FirstURL: "https://web-scraping.dev/products",
		},
	},
	{
		name:    "run info of a failed run",
		op:      "run info",
		request: "GET /run/run-2/info key=" + cloudBrowserKey + " ua=Scrapfly-Go-SDK",
		answer:  `{"run_id":"run-2","state":"finished","success":false,"error_code":"ERR::BROWSER::SESSION_TIMEOUT"}`,
		call:    func(c *Client) (any, error) { return c.CloudBrowserRunInfo("run-2") },
		want:    &CloudBrowserRunInfo{RunID: "run-2", State: "finished", ErrorCode: "ERR::BROWSER::SESSION_TIMEOUT"},
	},
	{
		name:    "run info of an id of three dots",
		op:      "run info",
		request: "GET /run/.../info key=" + cloudBrowserKey + " ua=Scrapfly-Go-SDK",
		answer:  `{"run_id":"...","state":"running"}`,
		call:    func(c *Client) (any, error) { return c.CloudBrowserRunInfo("...") },
		want:    &CloudBrowserRunInfo{RunID: "...", State: "running"},
	},
	{
		name:    "run stop",
		op:      "run stop",
		request: "POST /run/run%2F1%3Fx/stop key=" + cloudBrowserKey + " ua=Scrapfly-Go-SDK",
		answer:  `{"success":true,"run_id":"run/1?x","session_id":"checkout flow/1","message":"Session terminated successfully"}`,
		call:    func(c *Client) (any, error) { return c.CloudBrowserRunStop("run/1?x") },
		want: &CloudBrowserStopResult{
			Success: true, RunID: "run/1?x", SessionID: "checkout flow/1", Message: "Session terminated successfully",
		},
	},
	{
		name:    "session stop",
		op:      "stop",
		request: "POST /session/checkout%20flow%2F1/stop key=" + cloudBrowserKey + " ua=Scrapfly-Go-SDK",
		answer:  `{"success":true,"run_id":"run-1","session_id":"checkout flow/1","message":"Session terminated successfully"}`,
		call:    func(c *Client) (any, error) { return nil, c.CloudBrowserSessionStop("checkout flow/1") },
		want:    nil,

		readsNoAnswer: true,
	},
}

func TestACloudBrowserCallSendsItsMethodToThePathOfItsID(t *testing.T) {
	for _, row := range cloudBrowserCalls {
		t.Run(row.name, func(t *testing.T) {
			client, api := newCloudBrowserAPI(t, http.StatusOK, row.answer)

			got, err := row.call(client)

			if err != nil {
				t.Fatalf("call: %v", err)
			}
			if seen := api.requests(); !reflect.DeepEqual(seen, []string{row.request}) {
				t.Errorf("requests %q, want %q", seen, row.request)
			}
			if !reflect.DeepEqual(got, row.want) {
				t.Errorf("answer %+v, want %+v", got, row.want)
			}
		})
	}
}

func TestAFailedCloudBrowserCallSaysWhy(t *testing.T) {
	failures := []struct {
		name   string
		status int
		body   string
		want   string // a format of the call's op: the whole error, or its start when prefix is set
		prefix bool

		// The failure is in the answer's JSON, which a call that reads no answer never decodes.
		inTheAnswer bool
	}{
		{"unknown id", http.StatusNotFound, `{"error":"Session not found or expired"}`,
			`%s failed with status 404: {"error":"Session not found or expired"}`, false, false},
		{"unavailable", http.StatusServiceUnavailable, `{"error":"unavailable"}`,
			`%s failed with status 503: {"error":"unavailable"}`, false, false},
		{"truncated answer", http.StatusOK, `{"run_id":`, "failed to decode %s response: unexpected EOF", false, true},
		{"connection closed", closeWithNoAnswer, "", "%s request failed: ", true, false},
	}
	for _, failure := range failures {
		for _, row := range cloudBrowserCalls {
			if failure.inTheAnswer && row.readsNoAnswer {
				continue
			}
			t.Run(failure.name+"/"+row.name, func(t *testing.T) {
				client, api := newCloudBrowserAPI(t, failure.status, failure.body)

				_, err := row.call(client)

				want := fmt.Sprintf(failure.want, row.op)
				if err == nil {
					t.Fatalf("no error, want %q", want)
				}
				if got := err.Error(); failure.prefix && !strings.HasPrefix(got, want) || !failure.prefix && got != want {
					t.Errorf("error %q, want %q", got, want)
				}
				if strings.Contains(err.Error(), "KEY") {
					t.Errorf("error %q holds the API key", err)
				}
				// A stop that went through answers 404 when it is sent again: no call is sent twice.
				if seen := api.requests(); len(seen) != 1 {
					t.Errorf("requests %q, want one", seen)
				}
			})
		}
	}
}
