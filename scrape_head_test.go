package scrapfly

import (
	"errors"
	"net/http"
	"testing"
)

func TestScrapeHeadNamesItsLogFromTheResponseHeaders(t *testing.T) {
	const uuid = "01J8Z3N7Q5HEADLOG00000TEST"
	const logURL = "https://web-scraping.dev/fixture/log/" + uuid
	both := map[string]string{"X-Scrapfly-Log": uuid, "X-Scrapfly-Log-Url": logURL}

	for _, tc := range []struct {
		name       string
		status     int
		headers    map[string]string
		wantUUID   string
		wantLogURL string
	}{
		{name: "both headers", status: http.StatusOK, headers: both, wantUUID: uuid, wantLogURL: logURL},
		{name: "uuid only", status: http.StatusOK, headers: map[string]string{"X-Scrapfly-Log": uuid}, wantUUID: uuid},
		{name: "none", status: http.StatusOK},
		{name: "failed scrape answered 422", status: http.StatusUnprocessableEntity, headers: both, wantUUID: uuid, wantLogURL: logURL},
		{name: "failed scrape answered 422 with no log headers", status: http.StatusUnprocessableEntity},
		{name: "failed answer naming a log URL but no scrape", status: http.StatusUnprocessableEntity, headers: map[string]string{"X-Scrapfly-Log-Url": logURL}},
		{name: "failed scrape answered 503", status: http.StatusServiceUnavailable, headers: both, wantUUID: uuid, wantLogURL: logURL},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodHead {
					t.Errorf("method = %s, want HEAD", r.Method)
				}
				for name, value := range tc.headers {
					w.Header().Set(name, value)
				}
				w.Header().Set("X-Fixture", "upstream")
				w.WriteHeader(tc.status)
			})

			result, err := client.Scrape(&ScrapeConfig{URL: "https://web-scraping.dev/product/1", Method: HttpMethodHead})

			gotUUID, gotLogURL := "", ""
			if tc.status == http.StatusOK {
				if err != nil {
					t.Fatalf("scrape: %v", err)
				}
				gotUUID, gotLogURL = result.UUID, result.Result.LogURL
				if result.Result.ResponseHeaders["x-fixture"] != "upstream" || result.Config.Method != "HEAD" {
					t.Errorf("response headers %v, config method %q: the HEAD result lost what it carried before", result.Result.ResponseHeaders, result.Config.Method)
				}
			} else {
				var apiErr *APIError
				if result != nil || !errors.As(err, &apiErr) || apiErr.HTTPStatusCode != tc.status {
					t.Fatalf("scrape answered %d: result %v, error %v, want an *APIError of that status", tc.status, result, err)
				}
				if named := tc.wantUUID != "" || tc.wantLogURL != ""; named != (apiErr.APIResponse != nil) {
					t.Fatalf("APIResponse = %v, want one only when the answer names a log (%t)", apiErr.APIResponse, named)
				}
				if apiErr.APIResponse != nil {
					gotUUID, gotLogURL = apiErr.APIResponse.UUID, apiErr.APIResponse.Result.LogURL
				}
			}

			if gotUUID != tc.wantUUID || gotLogURL != tc.wantLogURL {
				t.Errorf("uuid = %q, log url = %q, want %q and %q", gotUUID, gotLogURL, tc.wantUUID, tc.wantLogURL)
			}
		})
	}
}

func TestScrapeErrorThatHoldsItsEnvelopeKeepsItsOwnLog(t *testing.T) {
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Scrapfly-Log", "from-the-header")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"uuid":"from-the-envelope","result":{"log_url":"https://web-scraping.dev/fixture/log/envelope","error":{"code":"ERR::SCRAPE::NETWORK_ERROR","message":"fixture"}}}`))
	})

	_, err := client.Scrape(&ScrapeConfig{URL: "https://web-scraping.dev/product/1"})

	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.APIResponse == nil {
		t.Fatalf("scrape error %v, want an *APIError holding the envelope", err)
	}
	if apiErr.APIResponse.UUID != "from-the-envelope" || apiErr.APIResponse.Result.LogURL != "https://web-scraping.dev/fixture/log/envelope" {
		t.Errorf("uuid = %q, log url = %q, want the envelope's", apiErr.APIResponse.UUID, apiErr.APIResponse.Result.LogURL)
	}
}
