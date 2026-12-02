package scrapfly

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestTheContentTypeTheCallerNamesIsSentInAnyCase(t *testing.T) {
	for _, row := range []struct {
		name        string
		headers     map[string]string
		body        string
		data        map[string]interface{}
		contentType string
		sentBody    string
	}{
		{"Content-Type with a body", map[string]string{"Content-Type": "application/json"}, `{"q":"x"}`, nil, "application/json", `{"q":"x"}`},
		{"content-type with a body", map[string]string{"content-type": "application/json"}, `{"q":"x"}`, nil, "application/json", `{"q":"x"}`},
		{"CONTENT-TYPE with a body", map[string]string{"CONTENT-TYPE": "application/json"}, `{"q":"x"}`, nil, "application/json", `{"q":"x"}`},
		{"none with a body", nil, `{"q":"x"}`, nil, "text/plain", `{"q":"x"}`},
		{"Content-Type with data", map[string]string{"Content-Type": "application/json"}, "", map[string]interface{}{"q": "x"}, "application/json", `{"q":"x"}`},
		{"Application/JSON with data", map[string]string{"Content-Type": "Application/JSON"}, "", map[string]interface{}{"q": "x"}, "Application/JSON", `{"q":"x"}`},
		{"Application/X-WWW-Form-Urlencoded with data", map[string]string{"Content-Type": "Application/X-WWW-Form-Urlencoded"}, "", map[string]interface{}{"q": "x"}, "Application/X-WWW-Form-Urlencoded", "q=x"},
		{"none with data", nil, "", map[string]interface{}{"q": "x"}, "application/x-www-form-urlencoded", "q=x"},
	} {
		t.Run(row.name, func(t *testing.T) {
			var query url.Values
			var sentBody string
			client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				query = r.URL.Query()
				raw, _ := io.ReadAll(r.Body)
				sentBody = string(raw)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"config":{"url":"https://httpbin.dev/anything"},"context":{},"uuid":"01","result":{"status":"DONE","success":true,"status_code":200,"content":"","error":null}}`))
			})
			cfg := &ScrapeConfig{URL: "https://httpbin.dev/anything", Method: HttpMethodPost, Headers: row.headers, Body: row.body, Data: row.data}

			if _, err := client.Scrape(cfg); err != nil {
				t.Fatalf("scrape: %v", err)
			}

			if got := query.Get("headers[content-type]"); got != row.contentType {
				t.Errorf("headers[content-type] = %q, want %q", got, row.contentType)
			}
			if sentBody != row.sentBody {
				t.Errorf("body = %q, want %q", sentBody, row.sentBody)
			}
			contentTypes := 0
			for key := range cfg.Headers {
				if strings.EqualFold(key, "content-type") {
					contentTypes++
				}
			}
			if contentTypes != 1 {
				t.Errorf("the config holds %d content-type headers, want 1: %v", contentTypes, cfg.Headers)
			}
		})
	}
}

func TestACookieHeaderInAnyCaseIsSentWithTheCookies(t *testing.T) {
	for _, name := range []string{"Cookie", "cookie", "COOKIE"} {
		t.Run(name, func(t *testing.T) {
			cfg := &ScrapeConfig{URL: "https://httpbin.dev/cookies", Headers: map[string]string{name: "a=1"}, Cookies: map[string]string{"b": "2"}}

			params, err := cfg.toAPIParamsWithValidation()

			if err != nil {
				t.Fatal(err)
			}
			if got := params.Get("headers[cookie]"); got != "a=1; b=2" {
				t.Errorf("headers[cookie] = %q, want %q", got, "a=1; b=2")
			}
		})
	}
}
