package scrapfly

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

// urlSafeB64Encode encodes data into URL-safe base64 format.
// This is used internally for encoding JS code and other parameters.
func urlSafeB64Encode(data string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(data))
}

// newRequest is http.NewRequest for a request of the API, with the key of the client.
func (c *Client) newRequest(method, url string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequest(method, url, body)
	if err != nil {
		return nil, err
	}
	c.authorize(req)
	return req, nil
}

// authorize sends the key as Authorization: Bearer, a header net/http drops on a redirect to another domain, or in the
// query when that header may be replaced.
func (c *Client) authorize(req *http.Request) {
	if req.URL.User == nil && c.usesHTTPTransport() {
		req.Header.Set("Authorization", "Bearer "+c.key)
		return
	}
	// The user of the host's address, or a transport of the caller's own, may take the Authorization header.
	query := req.URL.Query()
	query.Set("key", c.key)
	req.URL.RawQuery = query.Encode()
}

// usesHTTPTransport reports whether requests leave through net/http's own transport.
func (c *Client) usesHTTPTransport() bool {
	transport := c.httpClient.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	_, ok := transport.(*http.Transport)
	return ok
}

// do sends req with the client's HTTP client; see doWithoutKey.
func (c *Client) do(req *http.Request) (*http.Response, error) {
	return doWithoutKey(c.httpClient, req)
}

// doWithoutKey sends req and masks the API key in a transport error: the
// *url.Error net/http returns prints the request URL, query included, and the
// address of a screenshot, of an attachment or of a request authorize leaves
// the key in holds it.
func doWithoutKey(client *http.Client, req *http.Request) (*http.Response, error) {
	resp, err := withoutReferer(client).Do(req)
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		urlErr.URL = withoutKey(urlErr.URL)
	}
	return resp, err
}

// maxRedirects is net/http's own limit.
const maxRedirects = 10

// withoutReferer returns client with no Referer on the redirects it follows.
func withoutReferer(client *http.Client) *http.Client {
	bare := *client
	bare.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		req.Header.Del("Referer")
		if client.CheckRedirect != nil {
			return client.CheckRedirect(req, via)
		}
		if len(via) >= maxRedirects {
			return fmt.Errorf("stopped after %d redirects", maxRedirects)
		}
		return nil
	}
	return &bare
}

// returnRedirect has send use c's HTTP client with the redirect of a scraped page returned as it is. The host's own, from
// http to https, is followed.
func (c *Client) returnRedirect(send func(*http.Client) (*http.Response, error)) (*http.Response, error) {
	client := *c.httpClient
	keeper := &locationKeeper{base: client.Transport}
	if keeper.base == nil {
		keeper.base = http.DefaultTransport
	}
	client.Transport = keeper
	resp, err := send(&client)
	if err == nil && keeper.location != nil {
		resp.Header["Location"] = keeper.location
	}
	return resp, err
}

// locationKeeper holds the Location of the last response back from http.Client, which returns a response without one,
// unless it is the address asked in https and http.Client sends the same request there.
// CheckRedirect alone is not enough: http.Client parses the Location before it asks, and fails on a malformed one.
type locationKeeper struct {
	base     http.RoundTripper
	location []string
}

func (k *locationKeeper) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := k.base.RoundTrip(req)
	k.location = nil
	if err == nil {
		k.location = resp.Header["Location"]
		if !isHTTPSUpgrade(req.URL, resp.Header.Get("Location")) || !keepsRequest(resp.StatusCode, req) {
			resp.Header.Del("Location")
		}
	}
	return resp, err
}

// keepsRequest reports whether http.Client follows a redirect of status with the method and the body of req: on any
// status but 307 and 308 it drops the body, and turns every method but GET and HEAD into GET.
func keepsRequest(status int, req *http.Request) bool {
	if status == http.StatusTemporaryRedirect || status == http.StatusPermanentRedirect {
		return true
	}
	return (req.Method == http.MethodGet || req.Method == http.MethodHead) && req.ContentLength == 0
}

// isHTTPSUpgrade reports whether location is asked, an http address on the standard port, with https and nothing else
// changed.
func isHTTPSUpgrade(asked *url.URL, location string) bool {
	to, err := url.Parse(location)
	if err != nil || asked.Scheme != "http" || to.Scheme != "https" {
		return false
	}
	if port := asked.Port(); port != "" && port != "80" {
		return false
	}
	if port := to.Port(); port != "" && port != "443" {
		return false
	}
	if to.User != nil || to.Fragment != "" || !strings.EqualFold(to.Hostname(), asked.Hostname()) {
		return false
	}
	return to.EscapedPath() == asked.EscapedPath() && to.RawQuery == asked.RawQuery
}

// withoutKey returns rawURL with the value of its key parameter masked.
func withoutKey(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		base, _, _ := strings.Cut(rawURL, "?")
		return base
	}
	// u.Query() drops a malformed pair silently, key included.
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		u.RawQuery = ""
		return u.String()
	}
	if !query.Has("key") {
		return rawURL
	}
	query.Set("key", "REDACTED")
	u.RawQuery = query.Encode()
	return u.String()
}

// fetchWithRetry performs an HTTP request with automatic retry logic for 5xx errors.
//
// It retries the request up to the specified number of times with a delay between attempts.
// Only server errors (5xx status codes) and network errors are retried.
// A timeout after the connection was made is returned at once, without a retry.
// The request body must support re-reading via req.GetBody for retries to work properly.
func fetchWithRetry(client *http.Client, req *http.Request, retries int, delay time.Duration) (*http.Response, error) {
	return fetch(client, req, retries, delay, true)
}

// fetchCharged is fetchWithRetry for a request that is charged each time it runs: it is sent again only when the
// connection was never made. A 5xx answer is returned as it is.
// net/http itself sends a GET again when a reused HTTP/1.1 connection drops before the answer; over HTTP/2 it does not.
func fetchCharged(client *http.Client, req *http.Request, retries int, delay time.Duration) (*http.Response, error) {
	return fetch(client, req, retries, delay, false)
}

// fetch sends req up to retries times. Unless it is repeatable, it is sent again only when the connection was never made.
func fetch(client *http.Client, req *http.Request, retries int, delay time.Duration, repeatable bool) (*http.Response, error) {
	var lastErr error
	// sent: a redirect is followed after a request was sent, so a dial that fails there is no reason to send it again.
	// It may be set before the bytes leave: the call is then sent less often, never twice.
	var sent atomic.Bool
	trace := &httptrace.ClientTrace{WroteHeaders: func() { sent.Store(true) }}
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), trace))

	for attempt := 0; attempt < retries; attempt++ {
		if attempt > 0 {
			time.Sleep(delay)
		}

		// We need to be able to re-read the body on retries
		var bodyReader io.ReadCloser
		if req.Body != nil {
			var err error
			// GetBody is a function that returns a new reader for the request body
			// This is essential for retries as the body can only be read once.
			bodyReader, err = req.GetBody()
			if err != nil {
				return nil, err
			}
			req.Body = bodyReader
		}

		resp, err := doWithoutKey(client, req)
		if err != nil {
			if isResponseTimeout(err) || !repeatable && (sent.Load() || !isDialError(err)) {
				return nil, err
			}
			lastErr = err
			DefaultLogger.Debug("request failed:", err, "retrying...")
			continue
		}

		if repeatable && resp.StatusCode >= 500 && resp.StatusCode < 600 {
			resp.Body.Close() // Close body to prevent resource leaks
			lastErr = (&APIError{Message: "server error", HTTPStatusCode: resp.StatusCode}).withScrapeLog(resp.Header)
			DefaultLogger.Debug("request failed with status", resp.StatusCode, "retrying...")
			continue
		}

		return resp, nil
	}
	return nil, lastErr
}

// isDialError reports whether the connection was never made, to the API or to the proxy in front of it, so that nothing
// was sent.
func isDialError(err error) bool {
	var opErr *net.OpError
	return errors.As(err, &opErr) && slices.Contains([]string{"dial", "proxyconnect", "socks connect"}, opErr.Op)
}

// isResponseTimeout reports whether the deadline (http.Client.Timeout, a read timeout or the
// request context's) ran out after the connection was made. A dial timeout is left out: that
// request never reached the API, so retrying it starts nothing twice.
func isResponseTimeout(err error) bool {
	if isDialError(err) {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

// ValidateExclusiveFields checks a struct for fields marked with the "exclusive" tag
// and ensures that only one field per exclusive group is set.
func ValidateExclusiveFields(s interface{}) error {
	v := reflect.ValueOf(s)

	if v.Kind() == reflect.Ptr {
		v = v.Elem()
	}

	if v.Kind() != reflect.Struct {
		return errors.New("input must be a struct")
	}

	exclusiveGroups := make(map[string]string)

	for i := 0; i < v.NumField(); i++ {
		field := v.Type().Field(i)
		tag := field.Tag.Get("exclusive")

		if tag != "" {
			fieldValue := v.Field(i)

			if !fieldValue.IsZero() {
				if existingField, found := exclusiveGroups[tag]; found {
					return fmt.Errorf("fields %s and %s are mutually exclusive", existingField, field.Name)
				}
				exclusiveGroups[tag] = field.Name
			}
		}
	}

	return nil
}

// ValidateRequiredFields checks a struct for fields with the `required:"true"` tag
// and returns an error if any of them are zero-valued.
func ValidateRequiredFields(s interface{}) error {
	v := reflect.ValueOf(s)
	if v.Kind() == reflect.Ptr {
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return errors.New("input must be a struct or a pointer to a struct")
	}

	for i := 0; i < v.NumField(); i++ {
		field := v.Type().Field(i)
		if field.Tag.Get("required") == "true" {
			if v.Field(i).IsZero() {
				return fmt.Errorf("field '%s' is required but was not set", field.Name)
			}
		}
	}

	return nil
}

// ValidateEnums checks fields tagged with `validate:"enum"`.
// It calls the IsValid() bool method on the field if it's a single value,
// or on each element if it's a slice.
func ValidateEnums(s interface{}) error {
	v := reflect.ValueOf(s)
	if v.Kind() == reflect.Ptr {
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return errors.New("input must be a struct or a pointer to a struct")
	}

	for i := 0; i < v.NumField(); i++ {
		field := v.Type().Field(i)
		if field.Tag.Get("validate") == "enum" {
			fieldValue := v.Field(i)

			// Skip validation for zero-valued fields (e.g., "" or nil slice).
			// The `required` tag should be used to enforce that a field is set.
			if fieldValue.IsZero() {
				continue
			}

			// Handle slices and single values differently.
			if fieldValue.Kind() == reflect.Slice {
				// It's a slice, so iterate over its elements.
				for j := 0; j < fieldValue.Len(); j++ {
					elem := fieldValue.Index(j)
					if err := validateSingleEnumValue(elem, field.Name); err != nil {
						return err
					}
				}
			} else {
				// It's a single value.
				if err := validateSingleEnumValue(fieldValue, field.Name); err != nil {
					return err
				}
			}
		}
	}

	return nil
}

// validateSingleEnumValue is a helper that checks if a reflect.Value has a valid
// IsValid() bool method and returns an error if the method returns false.
func validateSingleEnumValue(v reflect.Value, fieldName string) error {
	// Find the IsValid method by name.
	isValidMethod := v.MethodByName("IsValid")

	// Check if the method exists.
	if !isValidMethod.IsValid() {
		return fmt.Errorf("field '%s' is tagged for enum validation but its type '%s' does not have an IsValid() bool method", fieldName, v.Type())
	}

	// Call the method. IsValid() takes no arguments.
	results := isValidMethod.Call(nil)

	// Ensure the method returns exactly one value, and that it's a boolean.
	if len(results) != 1 || results[0].Kind() != reflect.Bool {
		return fmt.Errorf("method IsValid() on field '%s' does not return a single boolean value", fieldName)
	}

	// If the result is false, the enum is invalid.
	if !results[0].Bool() {
		// v.Interface() will call the String() method, giving a nice error message.
		return fmt.Errorf("field '%s' contains an invalid enum value: '%v'", fieldName, v.Interface())
	}

	return nil
}
