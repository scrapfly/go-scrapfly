package scrapfly

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	js_scenario "github.com/scrapfly/go-scrapfly/v2/scenario"
)

// ScrapeConfig configures a web scraping request to the Scrapfly API.
//
// This struct contains all available options for customizing scraping behavior,
// including proxy settings, JavaScript rendering, data extraction, and more.
//
// Example:
//
//	config := &scrapfly.ScrapeConfig{
//	    URL:       "https://web-scraping.dev",
//	    Country:   "us",
//	    Unblocker: scrapfly.BoolPtr(true),
//	    Cache:     true,
//	    Format:    scrapfly.FormatMarkdown,
//	}
type ScrapeConfig struct {
	// URL is the target URL to scrape (required).
	URL string `required:"true"`
	// Method is the HTTP method to use (GET, POST, PUT, PATCH). Defaults to GET.
	Method HttpMethod
	// Body is the raw request body for POST/PUT/PATCH requests.
	Body string
	// Data is a map that will be encoded as request body based on Content-Type.
	// Cannot be used together with Body.
	Data map[string]interface{}
	// Headers are custom HTTP headers to send with the request.
	Headers map[string]string
	// Cookies are cookies to include in the request.
	Cookies map[string]string
	// Country accepts a country code, a comma-separated list, exclusions
	// ("-us,-ca"), or weighted entries ("us:1,ca:2").
	Country string
	// ProxyPool selects the proxy pool: PublicDataCenterPool (the default),
	// PublicResidentialPool or PublicTorPool. Empty sends no proxy_pool.
	ProxyPool ProxyPool
	// RenderJS enables JavaScript rendering using a headless browser.
	RenderJS bool
	// Unblocker turns the Unblocker (anti-bot bypass, formerly "ASP") on.
	//
	// nil means unset; set it with BoolPtr(true) / BoolPtr(false).
	// Serialized as the "asp" query parameter — the wire key is unchanged.
	// See resolveUnblocker for the ASP/Unblocker precedence rule.
	//
	// The two names are two INDEPENDENT fields, not an aliased pair: writing
	// one never updates the other, so reading Unblocker after setting ASP
	// returns nil, and ASP: true wins no matter which was written last. To turn
	// the feature off, clear ASP — setting Unblocker to BoolPtr(false) does not
	// override an ASP: true. Use UnblockerEnabled to read what will actually go
	// on the wire. The other Scrapfly SDKs expose one storage slot behind two
	// names, so this and the ASP: false + Unblocker: BoolPtr(true) row are the
	// two places Go answers differently; both follow from ASP being a plain
	// bool, which cannot be retyped without breaking every existing caller.
	Unblocker *bool
	// ASP enables the Unblocker (formerly Anti-Scraping Protection).
	//
	// Deprecated: use Unblocker. ASP keeps working forever; it is only the
	// documented name that changed. When ASP is true it wins over Unblocker,
	// because a plain bool cannot distinguish "unset" from "explicitly false"
	// and honouring it is the only way an old caller keeps its feature.
	ASP bool
	// Cache enables response caching.
	Cache bool
	// CacheTTL sets the cache time-to-live in seconds.
	CacheTTL int
	// CacheClear forces cache refresh for this request.
	CacheClear bool
	// Timeout sets the maximum time in milliseconds to wait for the request.
	Timeout int
	// Retry enables automatic retries on failure. The zero value sends
	// retry=false and turns them off: set Retry: true to keep them.
	Retry bool
	// Session maintains a persistent browser session across requests.
	Session string
	// SessionStickyProxy keeps the same proxy for all requests in a session.
	// nil means the server default (sticky on); set to &false to opt out.
	SessionStickyProxy *bool
	// Tags are custom tags for organizing and filtering requests.
	Tags []string
	// Webhook is the name of a webhook to call after the request completes.
	Webhook string
	// Debug enables debug mode for viewing request details in the dashboard.
	Debug bool
	// SSL enables SSL certificate verification details capture.
	SSL bool
	// DNS enables DNS resolution details capture.
	DNS bool
	// CorrelationID is a custom ID for tracking requests across systems.
	CorrelationID string
	// Format specifies the output format for the scraped content.
	Format Format `validate:"enum"`
	// FormatOptions are additional options for the content format.
	FormatOptions []FormatOption `validate:"enum"`
	// ExtractionTemplate is the name of a saved extraction template.
	// it is exclusve with other extraction options
	ExtractionTemplate string `exclusive:"extraction"`
	// ExtractionEphemeralTemplate is an inline extraction template definition.
	// it is exclusve with other extraction options
	ExtractionEphemeralTemplate map[string]interface{} `exclusive:"extraction"`
	// ExtractionPrompt is an AI prompt for extracting structured data.
	// it is exclusve with other extraction options
	ExtractionPrompt string `exclusive:"extraction"`
	// ExtractionModel specifies which AI model to use for extraction.
	// it is exclusve with other extraction options
	ExtractionModel ExtractionModel `exclusive:"extraction" validate:"enum"`
	// WaitForSelector waits for a CSS selector to appear before capturing (requires RenderJS).
	WaitForSelector string
	// RenderingWait is additional wait time in milliseconds after page load (requires RenderJS).
	RenderingWait int
	// AutoScroll automatically scrolls the page to load lazy content (requires RenderJS).
	AutoScroll bool
	// Screenshots is a map of screenshot names to CSS selectors (requires RenderJS).
	Screenshots map[string]string
	// ScreenshotFlags are options for screenshot capture.
	ScreenshotFlags []ScreenshotFlag `validate:"enum"`
	// JS is custom JavaScript code to execute in the browser (requires RenderJS).
	JS string
	// JSScenario is a sequence of browser actions to perform (requires RenderJS).
	JSScenario []js_scenario.JSScenarioStep
	// OS spoofs the operating system in the User-Agent: win11, mac, linux, chromeos, android, iphone, ipad.
	OS string
	// Lang sets the Accept-Language header values.
	Lang []string
	// BrowserBrand selects the Chromium-based browser for fingerprint generation.
	// Valid values: "chrome", "edge", "brave", "opera". Empty = default chrome.
	// Invalid values are silently dropped by the server.
	BrowserBrand string
	// CostBudget limits the maximum API credit cost for unblocker retries.
	// The unblocker dynamically upgrades proxy/browser to bypass protection;
	// this caps spending.
	CostBudget int
	// Geolocation spoofs the browser's geolocation. Format: "latitude,longitude".
	Geolocation string
	// RenderingStage controls when the browser considers the page loaded (requires RenderJS).
	// Valid values: "complete" (default), "domcontentloaded".
	RenderingStage string
	// ProxifiedResponse returns the raw upstream response (target's status,
	// headers, body) instead of the JSON envelope. When true, callers must
	// use ScrapeProxified() instead of Scrape(), which returns *http.Response.
	ProxifiedResponse bool
}

// processBody handles the Data and Body fields for POST/PUT/PATCH requests.
// It converts the Data map to the appropriate body format based on Content-Type.
// This is an internal method used during request preparation.
func (c *ScrapeConfig) processBody() error {
	method := strings.ToUpper(c.Method.String())
	if method != "POST" && method != "PUT" && method != "PATCH" {
		return nil
	}

	if c.Body != "" && c.Data != nil {
		return fmt.Errorf("%w: cannot set both Body and Data", ErrScrapeConfig)
	}

	if c.Data != nil {
		contentType, ok := c.header("content-type")
		if !ok {
			contentType = "application/x-www-form-urlencoded"
			if c.Headers == nil {
				c.Headers = make(map[string]string)
			}
			c.Headers["content-type"] = contentType
		}

		mediaType := strings.ToLower(contentType)
		switch {
		case strings.Contains(mediaType, "application/json"):
			jsonData, err := json.Marshal(c.Data)
			if err != nil {
				return err
			}
			c.Body = string(jsonData)
		case strings.Contains(mediaType, "application/x-www-form-urlencoded"):
			values := url.Values{}
			for k, v := range c.Data {
				values.Set(k, fmt.Sprint(v))
			}
			c.Body = values.Encode()
		default:
			return fmt.Errorf("%w: unsupported content-type for Data field: %s. Use Body field instead", ErrScrapeConfig, contentType)
		}
	}

	if c.Body != "" {
		if _, ok := c.header("content-type"); !ok {
			if c.Headers == nil {
				c.Headers = make(map[string]string)
			}
			c.Headers["content-type"] = "text/plain"
		}
	}
	return nil
}

// header returns the value of the header name, whatever the case of its key in Headers.
func (c *ScrapeConfig) header(name string) (string, bool) {
	for key, value := range c.Headers {
		if strings.EqualFold(key, name) {
			return value, true
		}
	}
	return "", false
}

func (c *ScrapeConfig) validateScenarioRendering() error {
	if len(c.JSScenario) > 0 && !c.RenderJS {
		return fmt.Errorf("%w: js_scenario requires render_js=true", ErrScrapeConfig)
	}
	return nil
}

func (c *ScrapeConfig) validateConfig() error {

	// validate exclusive fields, see struct tags
	if err := ValidateExclusiveFields(c); err != nil {
		return err
	}
	// validate required fields, see struct tags
	if err := ValidateRequiredFields(c); err != nil {
		return err
	}
	// validate enums, see struct tags
	if err := ValidateEnums(c); err != nil {
		return err
	}

	if err := c.validateCountry(); err != nil {
		return err
	}

	if err := c.validateScenarioRendering(); err != nil {
		return err
	}
	if len(c.JSScenario) > 0 {
		if _, err := json.Marshal(c.JSScenario); err != nil {
			return fmt.Errorf("failed to marshal js_scenario: %w", err)
		}
	}

	if c.RenderJS {
		if len(c.Screenshots) > 0 {
			for name, value := range c.Screenshots {
				if value == "" {
					return fmt.Errorf("%w: screenshots[%s] require either a selector or fullpage", ErrScrapeConfig, name)
				}
			}
		}
	}

	if c.ExtractionEphemeralTemplate != nil {
		_, err := json.Marshal(c.ExtractionEphemeralTemplate)
		if err != nil {
			return fmt.Errorf("failed to marshal extraction_ephemeral_template: %w", err)
		}
	}

	for key, value := range c.Headers {
		if key == "" || value == "" {
			return fmt.Errorf("%w: headers key and value cannot be empty, found key: %s, value: %s", ErrScrapeConfig, key, value)
		}
	}

	if len(c.Cookies) > 0 {
		for name, value := range c.Cookies {
			if name == "" || value == "" {
				return fmt.Errorf("%w: cookies name and value cannot be empty, found name: %s, value: %s", ErrScrapeConfig, name, value)
			}
		}
	}

	return nil
}

// validateCountry checks each entry without changing the requested selection.
func (c *ScrapeConfig) validateCountry() error {
	if c.Country == "" {
		return nil
	}
	for _, entry := range strings.Split(c.Country, ",") {
		code := entry
		if strings.HasPrefix(entry, "-") {
			code = strings.TrimPrefix(entry, "-")
		} else if before, weightText, weighted := strings.Cut(entry, ":"); weighted {
			code = before
			weight, err := strconv.ParseInt(weightText, 10, 8)
			if err != nil || weight <= 0 {
				return fmt.Errorf("%w: invalid country weight: %s", ErrScrapeConfig, entry)
			}
		}
		if utf8.RuneCountInString(code) != 2 {
			return fmt.Errorf("%w: invalid country entry: %s", ErrScrapeConfig, entry)
		}
	}
	return nil
}

// toAPIParamsWithValidation converts the ScrapeConfig into URL parameters for the Scrapfly API.
// This is an internal method used by the Client to prepare API requests.
func (c *ScrapeConfig) toAPIParamsWithValidation() (url.Values, error) {

	// validate exclusive fields, see struct tags
	if err := c.validateConfig(); err != nil {
		return nil, err
	}

	params := url.Values{}

	params.Set("url", c.URL)

	if c.Country != "" {
		country := strings.ToLower(c.Country)
		params.Set("country", country)
	}

	if c.ProxyPool != "" {
		params.Set("proxy_pool", string(c.ProxyPool))
	}

	if c.RenderJS {
		params.Set("render_js", "true")
		if c.WaitForSelector != "" {
			params.Set("wait_for_selector", c.WaitForSelector)
		}
		if c.RenderingWait > 0 {
			params.Set("rendering_wait", fmt.Sprint(c.RenderingWait))
		}
		if c.AutoScroll {
			params.Set("auto_scroll", "true")
		}
		if c.JS != "" {
			params.Set("js", urlSafeB64Encode(c.JS))
		}
		if len(c.JSScenario) > 0 {
			scenarioJSON, _ := json.Marshal(c.JSScenario)
			params.Set("js_scenario", urlSafeB64Encode(string(scenarioJSON)))
		}
		if len(c.Screenshots) > 0 {
			for name, value := range c.Screenshots {
				params.Set(fmt.Sprintf("screenshots[%s]", name), value)
			}
		}
		if len(c.ScreenshotFlags) > 0 {
			var flags []string
			for _, flag := range c.ScreenshotFlags {
				flags = append(flags, string(flag))
			}
			params.Set("screenshot_flags", strings.Join(flags, ","))
		}
	}

	// Wire key stays "asp" for both ASP and Unblocker — see resolveUnblocker.
	if resolveUnblocker(c.ASP, c.Unblocker) {
		params.Set("asp", "true")
	}
	if !c.Retry {
		params.Set("retry", "false")
	}
	if c.Cache {
		params.Set("cache", "true")
		if c.CacheTTL > 0 {
			params.Set("cache_ttl", fmt.Sprint(c.CacheTTL))
		}
		if c.CacheClear {
			params.Set("cache_clear", "true")
		}
	}
	if c.Timeout > 0 {
		params.Set("timeout", fmt.Sprint(c.Timeout))
	}
	if c.Debug {
		params.Set("debug", "true")
	}
	if c.SSL {
		params.Set("ssl", "true")
	}
	if c.DNS {
		params.Set("dns", "true")
	}
	if c.CorrelationID != "" {
		params.Set("correlation_id", c.CorrelationID)
	}

	if len(c.Tags) > 0 {
		params.Set("tags", strings.Join(c.Tags, ","))
	}
	if c.Webhook != "" {
		params.Set("webhook_name", c.Webhook)
	}

	if c.Session != "" {
		params.Set("session", c.Session)
		if c.SessionStickyProxy != nil {
			params.Set("session_sticky_proxy", strconv.FormatBool(*c.SessionStickyProxy))
		}
	}

	if c.OS != "" {
		params.Set("os", c.OS)
	}
	if len(c.Lang) > 0 {
		params.Set("lang", strings.Join(c.Lang, ","))
	}
	if c.BrowserBrand != "" {
		params.Set("browser_brand", c.BrowserBrand)
	}
	if c.ProxifiedResponse {
		params.Set("proxified_response", "true")
	}
	if c.CostBudget > 0 {
		params.Set("cost_budget", fmt.Sprint(c.CostBudget))
	}
	if c.Geolocation != "" {
		params.Set("geolocation", c.Geolocation)
	}
	if c.RenderingStage != "" && c.RenderingStage != "complete" {
		params.Set("rendering_stage", c.RenderingStage)
	}

	if c.Format != "" {
		formatVal := c.Format.String()
		if len(c.FormatOptions) > 0 {
			var opts []string
			for _, opt := range c.FormatOptions {
				opts = append(opts, string(opt))
			}
			formatVal += ":" + strings.Join(opts, ",")
		}
		params.Set("format", formatVal)
	}

	if c.ExtractionTemplate != "" {
		params.Set("extraction_template", "persistent:"+c.ExtractionTemplate)
	} else if c.ExtractionEphemeralTemplate != nil {
		templateJSON, _ := json.Marshal(c.ExtractionEphemeralTemplate)
		params.Set("extraction_template", "ephemeral:"+urlSafeB64Encode(string(templateJSON)))
	} else if c.ExtractionPrompt != "" {
		params.Set("extraction_prompt", c.ExtractionPrompt)
	} else if c.ExtractionModel != "" {
		params.Set("extraction_model", string(c.ExtractionModel))
	}

	for key, value := range c.Headers {
		params.Set(fmt.Sprintf("headers[%s]", strings.ToLower(key)), value)
	}

	if len(c.Cookies) > 0 {
		var cookieParts []string
		for name, value := range c.Cookies {
			cookieParts = append(cookieParts, fmt.Sprintf("%s=%s", name, value))
		}
		cookieHeader := strings.Join(cookieParts, "; ")

		existingCookie, _ := c.header("cookie")
		if existingCookie != "" {
			params.Set("headers[cookie]", existingCookie+"; "+cookieHeader)
		} else {
			params.Set("headers[cookie]", cookieHeader)
		}
	}

	return params, nil
}
