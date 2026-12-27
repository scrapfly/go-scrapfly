package scrapfly

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

// TestNewWithHostVerifySSL: a certificate nobody signed is refused, unless verifySSL is false.
func TestNewWithHostVerifySSL(t *testing.T) {
	for name, verifySSL := range map[string]bool{"verified": true, "not verified": false} {
		t.Run(name, func(t *testing.T) {
			requests := 0
			api := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests++
				_, _ = io.WriteString(w, "{}")
			}))
			api.Config.ErrorLog = log.New(io.Discard, "", 0)
			api.StartTLS()
			t.Cleanup(api.Close)
			client, err := NewWithHost("__API_KEY__", api.URL, verifySSL)
			if err != nil {
				t.Fatal(err)
			}

			_, _ = client.Account()

			if answered := requests == 1; answered == verifySSL {
				t.Errorf("%d requests served", requests)
			}
		})
	}
}

// TestNewWithHostTLSConfig: verifySSL false keeps the TLS configuration of http.DefaultTransport, and changes it for the
// client alone.
func TestNewWithHostTLSConfig(t *testing.T) {
	plain := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = plain })
	refuse := errors.New("refused")
	config := &tls.Config{
		ServerName:            "api.web-scraping.dev",
		VerifyPeerCertificate: func([][]byte, [][]*x509.Certificate) error { return refuse },
		VerifyConnection:      func(tls.ConnectionState) error { return refuse },
	}
	http.DefaultTransport = &http.Transport{TLSClientConfig: config}

	client, err := NewWithHost("__API_KEY__", "https://127.0.0.1", false)

	if err != nil {
		t.Fatal(err)
	}
	got := client.HTTPClient().Transport.(*http.Transport).TLSClientConfig
	if got.ServerName != config.ServerName || !got.InsecureSkipVerify {
		t.Errorf("server name %q, not verified %t", got.ServerName, got.InsecureSkipVerify)
	}
	if got.VerifyPeerCertificate != nil || got.VerifyConnection != nil {
		t.Error("a callback still verifies")
	}
	if config.InsecureSkipVerify || config.VerifyConnection == nil {
		t.Error("http.DefaultTransport no longer verifies")
	}
}

// TestNewWithHostHTTP2: a plain http.Transport set as http.DefaultTransport reaches a host that speaks HTTP/2.
func TestNewWithHostHTTP2(t *testing.T) {
	plain := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = plain })
	for name, verifySSL := range map[string]bool{"verified": true, "not verified": false} {
		t.Run(name, func(t *testing.T) {
			var protocols []string
			api := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				protocols = append(protocols, r.Proto)
				_, _ = io.WriteString(w, "{}")
			}))
			api.EnableHTTP2 = true
			api.StartTLS()
			t.Cleanup(api.Close)
			http.DefaultTransport = &http.Transport{}
			client, err := NewWithHost("__API_KEY__", api.URL, verifySSL)
			if err != nil {
				t.Fatal(err)
			}
			roots := x509.NewCertPool()
			roots.AddCert(api.Certificate())
			client.HTTPClient().Transport.(*http.Transport).TLSClientConfig.RootCAs = roots

			_, err = client.Account()

			if !slices.Equal(protocols, []string{"HTTP/2.0"}) {
				t.Errorf("protocols %q, error %v", protocols, err)
			}
		})
	}
}

// TestNewWithHostDefaultTransport: a client of a program that replaced http.DefaultTransport uses it, and cannot turn its
// verification off.
func TestNewWithHostDefaultTransport(t *testing.T) {
	plain := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = plain })
	var hosts []string
	http.DefaultTransport = roundTripper(func(r *http.Request) (*http.Response, error) {
		hosts = append(hosts, r.URL.Host)
		return nil, errors.New("not sent")
	})

	client, err := NewWithHost("__API_KEY__", "https://api.web-scraping.dev", true)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = client.Account()
	unverified, err := NewWithHost("__API_KEY__", "https://api.web-scraping.dev", false)

	if !slices.Contains(hosts, "api.web-scraping.dev") {
		t.Errorf("hosts = %q through http.DefaultTransport", hosts)
	}
	if err == nil || unverified != nil {
		t.Errorf("verifySSL false: client %v, error %v", unverified, err)
	}
}
