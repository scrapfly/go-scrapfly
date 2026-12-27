package scrapfly

import (
	"errors"
	"net/url"
	"strings"
	"testing"
)

// TestTransportErrorMasksKey: a request to a host with a user name has the key in its address, and its error does not.
func TestTransportErrorMasksKey(t *testing.T) {
	client, err := NewWithHost("scp-live-0123456789abcdef", "http://user:secret@127.0.0.1:1", false)
	if err != nil {
		t.Fatal(err)
	}

	for name, call := range map[string]func() error{
		"VerifyAPIKey":       func() error { _, err := client.VerifyAPIKey(); return err },
		"CrawlStatus":        func() error { _, err := client.CrawlStatus("id"); return err },
		"CrawlsPromptAnswer": func() error { _, err := client.CrawlsPromptAnswer([]string{"id"}, "q", nil); return err },
		"CrawlsPrompt": func() error {
			return client.CrawlsPrompt([]string{"id"}, "q", nil, func(CrawlerPromptEvent) error { return nil })
		},
	} {
		t.Run(name, func(t *testing.T) {
			err := call()

			var urlErr *url.Error
			if !errors.As(err, &urlErr) {
				t.Fatalf("got %T %v, want a *url.Error", err, err)
			}
			if text := err.Error(); strings.Contains(text, "0123456789abcdef") || !strings.Contains(text, "key=REDACTED") {
				t.Errorf("the error does not mask the key: %v", err)
			}
		})
	}
}

func TestWithoutKey(t *testing.T) {
	for raw, want := range map[string]string{
		"https://api.scrapfly.io/scrape?key=scp-live-abc&url=https%3A%2F%2Fweb-scraping.dev": "https://api.scrapfly.io/scrape?key=REDACTED&url=https%3A%2F%2Fweb-scraping.dev",
		"https://api.scrapfly.io/account":      "https://api.scrapfly.io/account",
		"https://api.scrapfly.io/scrape?url=a": "https://api.scrapfly.io/scrape?url=a",
		"https://api.scrapfly.io/x?key=%zz":    "https://api.scrapfly.io/x",
	} {
		if got := withoutKey(raw); got != want {
			t.Errorf("withoutKey(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestScreenshotDownloadErrorDoesNotPrintTheKey(t *testing.T) {
	_, err := (&Screenshot{URL: "http://127.0.0.1:1/scrape/screenshot/abc?key=scp-live-0123456789abcdef"}).Image()
	if err == nil || strings.Contains(err.Error(), "0123456789abcdef") {
		t.Errorf("expected a transport error without the key, got %v", err)
	}
}
