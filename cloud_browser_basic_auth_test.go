package scrapfly

import (
	"net/http"
	"net/url"
	"testing"
)

func TestCloudBrowserBasicAuth(t *testing.T) {
	client := &Client{key: "scp-test-key"}
	config := &CloudBrowserConfig{ProxyPool: "datacenter", BasicAuth: true}

	endpoint, err := url.Parse(client.CloudBrowser(config))
	header := client.CloudBrowserHeader(config)

	if err != nil {
		t.Fatal(err)
	}
	query := endpoint.Query()
	for _, name := range []string{"api_key", "key", "basic_auth"} {
		if query.Has(name) {
			t.Errorf("URL carries %s: %v", name, query)
		}
	}
	if query.Get("proxy_pool") != "datacenter" {
		t.Errorf("unexpected proxy_pool: %v", query)
	}
	if got := header.Get("Authorization"); got != "Basic c2NwLXRlc3Qta2V5Og==" {
		t.Errorf("Authorization = %q", got)
	}
	if len(header) != 1 {
		t.Errorf("unexpected header: %v", header)
	}
	username, password, ok := (&http.Request{Header: header}).BasicAuth()
	if !ok || username != "scp-test-key" || password != "" {
		t.Errorf("BasicAuth() = %q, %q, %t", username, password, ok)
	}
}

func TestCloudBrowserBasicAuthOff(t *testing.T) {
	client := &Client{key: "scp-test-key"}

	for _, tc := range []struct {
		name   string
		config *CloudBrowserConfig
	}{
		{"nil", nil},
		{"zero", &CloudBrowserConfig{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := client.CloudBrowser(tc.config); got != "wss://browser.scrapfly.io?api_key=scp-test-key" {
				t.Errorf("URL = %q", got)
			}
			if header := client.CloudBrowserHeader(tc.config); len(header) != 0 {
				t.Errorf("header = %v", header)
			}
		})
	}
}
