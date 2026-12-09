package scrapfly

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	defaultCloudBrowserHost = "https://browser.scrapfly.io"
)

// NetworkPolicy allows or blocks domains (including their subdomains) and IP addresses.
type NetworkPolicy struct {
	Allow []string `json:"allow,omitempty"`
	Block []string `json:"block,omitempty"`
}

// CloudBrowserConfig configures a Cloud Browser session.
type CloudBrowserConfig struct {
	// ProxyPool is "datacenter", "residential", "tor" or "byop".
	ProxyPool string `json:"proxy_pool,omitempty"`
	// OS is the fingerprint operating system: linux, windows, macos, android, iphone, ipad.
	OS      string `json:"os,omitempty"`
	Country string `json:"country,omitempty"`
	// Lang is the browser UI language — the singular navigator.language base
	// tag (e.g. "en"). Empty means the server derives it from Country.
	Lang string `json:"lang,omitempty"`
	// Languages is the ordered language preference list driving
	// navigator.languages and the q-weighted Accept-Language header
	// (e.g. []string{"fr-FR", "fr", "en-US"}). Sent comma-joined; capped
	// server-side at 3 entries.
	Languages    []string `json:"languages,omitempty"`
	Session      string   `json:"session,omitempty"`
	ShareCDP     bool     `json:"share_cdp,omitempty"` // Join an existing named browser on a new tab.
	Timeout      int      `json:"timeout,omitempty"`   // Session timeout in seconds (default 900)
	BlockImages  bool     `json:"block_images,omitempty"`
	BlockStyles  bool     `json:"block_styles,omitempty"`
	BlockFonts   bool     `json:"block_fonts,omitempty"`
	BlockMedia   bool     `json:"block_media,omitempty"`
	Screenshot   bool     `json:"screenshot,omitempty"`
	Cache        bool     `json:"cache,omitempty"`
	Blacklist    bool     `json:"blacklist,omitempty"`
	Debug        bool     `json:"debug,omitempty"`
	Resolution   string   `json:"resolution,omitempty"`
	Extensions   []string `json:"extensions,omitempty"`
	BrowserBrand string   `json:"browser_brand,omitempty"`

	// TargetURL is the URL this session will scrape. It is not navigated to —
	// the browser still goes wherever you drive it over CDP — but declaring it
	// helps Scrapfly's proxy network route the traffic accordingly and pick the
	// fingerprint for that site before the browser starts.
	//
	// Strongly recommended. Routing is decided once, when the session opens, so
	// a session declared without a target cannot be re-routed afterwards.
	//
	// Must be an absolute URL including the scheme ("https://web-scraping.dev"); a
	// bare hostname is rejected server-side and silently leaves the session
	// without a declared target.
	TargetURL string `json:"target_url,omitempty"`

	// NetworkPolicy restricts the hosts this session can reach.
	NetworkPolicy *NetworkPolicy `json:"network_policy,omitempty"`

	// BYOPProxy is a "Bring Your Own Proxy" URL that the Cloud Browser will use
	// instead of Scrapfly's managed proxy pools.
	//
	// Format: {protocol}://{user}:{pass}@{host}:{port}
	// Supported protocols: http, https, socks5, socks5h, socks5+udp, socks5h+udp.
	// The +udp variants enable HTTP/3 (QUIC) via SOCKS5 UDP ASSOCIATE — only
	// works with proxy providers that implement RFC 1928 UDP ASSOCIATE.
	//
	// Requires a Custom plan subscription.
	// See https://scrapfly.io/docs/cloud-browser-api/byop for details.
	BYOPProxy string `json:"byop_proxy,omitempty"`

	// EnableMCP enables the Cloud Browser's built-in Model Context Protocol (MCP) support.
	// When true, the browser exposes a streamable-HTTP MCP endpoint for AI agents.
	EnableMCP bool `json:"enable_mcp,omitempty"`

	// SolveCaptcha arms the Cloud Browser's built-in captcha detector + solver on the
	// first page attach. Turnstile, DataDome slider, reCAPTCHA, GeeTest,
	// PerimeterX hold, and puzzle-click captchas are handled automatically —
	// no extra CDP calls from the client.
	//
	// Billed per solved captcha, at the price of its type (Supported Captcha
	// Types in the docs below); a failed attempt (captchaError) costs nothing
	// unless the captcha's solve had started.
	// See https://scrapfly.io/docs/cloud-browser-api/captcha-solver for details.
	SolveCaptcha bool `json:"solve_captcha,omitempty"`

	// Vault is the credential vault NAME to attach to the session — the
	// alphanumeric name you gave it at create time. The API resolves it to
	// the vault scoped to your api-key's project and environment, then
	// injects its credentials (passwords, passkeys, cookies, TOTP codes)
	// into matching origins via CDP. Pair with VaultKey — the customer-held
	// base64 32-byte key the API needs to decrypt the vault for this session
	// only. Both land on the wss:// URL as query parameters; the API never
	// persists VaultKey.
	//
	// Treat VaultKey as secret material — never log it.
	Vault    string `json:"vault,omitempty"`
	VaultKey string `json:"vault_key,omitempty"`

	// EnableVNC turns on the human-in-the-loop VNC channel (operator attach
	// via Scrapfly's VNC mux at :5901).
	EnableVNC bool `json:"enable_vnc,omitempty"`

	// VNCPassword is the customer-chosen VNC password. Required when
	// EnableVNC is true and HITLAllowedNetworks is empty.
	VNCPassword string `json:"vnc_password,omitempty"`

	// EnableRTC turns on the human-in-the-loop WebRTC channel.
	EnableRTC bool `json:"enable_rtc,omitempty"`

	// RTCUsername is the WebRTC username. Defaults to "scrapfly" server-side.
	RTCUsername string `json:"rtc_username,omitempty"`

	// RTCPassword is the customer-chosen WebRTC password. Required when
	// EnableRTC is true and HITLAllowedNetworks is empty.
	RTCPassword string `json:"rtc_password,omitempty"`

	// HITLAllowedNetworks lists source IPs / CIDRs trusted to attach to
	// the HITL channels (VNC + WebRTC + downloads) without credentials.
	HITLAllowedNetworks []string `json:"hitl_allowed_networks,omitempty"`

	// DownloadsStream makes ScrapiumBrowser.getDownloads return large downloaded
	// files as IO stream handles instead of inline base64: read them with
	// CloudBrowserDownloads. See
	// https://scrapfly.io/docs/cloud-browser-api/file-downloads#large-downloads
	DownloadsStream bool `json:"downloads_stream,omitempty"`

	// BasicAuth sends the API key in an Authorization: Basic header
	// (CloudBrowserHeader) instead of the api_key query parameter.
	BasicAuth bool `json:"basic_auth,omitempty"`
}

// WebSocketHeader returns the headers of the WebSocket handshake: with
// BasicAuth, an Authorization: Basic header holding base64("<apiKey>:");
// otherwise an empty header.
func (cfg *CloudBrowserConfig) WebSocketHeader(apiKey string) http.Header {
	header := http.Header{}
	if cfg == nil || !cfg.BasicAuth {
		return header
	}
	header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(apiKey+":")))
	return header
}

// CloudBrowserHeader returns the headers of the Cloud Browser WebSocket
// handshake for config, using this client's api key: pass them to the
// WebSocket dialer with the URL CloudBrowser returns.
func (c *Client) CloudBrowserHeader(config *CloudBrowserConfig) http.Header {
	return config.WebSocketHeader(c.key)
}

// ProjectSalt returns the deterministic project salt for an api key
// (sha256(apiKey)[:8]). The Cloud Browser service returns the same value as
// the X-Browser-Project-Salt response header on VNC-enabled upgrades, where
// the salt is also the VNC password prefix (<salt>-<password>).
func ProjectSalt(apiKey string) string {
	sum := sha256.Sum256([]byte(apiKey))
	return hex.EncodeToString(sum[:])[:8]
}

// CloudBrowserProjectSalt returns the project salt for this client's api key.
func (c *Client) CloudBrowserProjectSalt() string {
	return ProjectSalt(c.key)
}

// VNCClientPassword returns the password a native VNC client must type to
// attach to a session created with this config: "<project_salt>-<VNCPassword>".
//
// Required by the VNC TCP endpoint (port 5901), which the server salts at
// allocation. The WebSocket endpoint /run/<run_id>/vnc takes the raw
// VNCPassword instead. Returns ErrVNCNotConfigured when the config carries
// no VNC credential to salt.
func (cfg *CloudBrowserConfig) VNCClientPassword(apiKey string) (string, error) {
	if cfg == nil || !cfg.EnableVNC || cfg.VNCPassword == "" {
		return "", ErrVNCNotConfigured
	}
	return ProjectSalt(apiKey) + "-" + cfg.VNCPassword, nil
}

// CloudBrowserVNCPassword returns the password a native VNC client must type
// to attach to a session created with config, using this client's api key.
func (c *Client) CloudBrowserVNCPassword(config *CloudBrowserConfig) (string, error) {
	return config.VNCClientPassword(c.key)
}

// CloudBrowser returns the Cloud Browser WebSocket connection URL. With
// config.BasicAuth the URL carries no api key: send CloudBrowserHeader on the
// handshake.
//
// On rejection the server sends a JSON error frame then a close frame
// with code 1008/1011/1013 and a "ERR::BROWSER::CODE: reason" string.
// See https://scrapfly.io/docs/cloud-browser-api/errors#websocket-close-frame
func (c *Client) CloudBrowser(config *CloudBrowserConfig) string {
	host := c.cloudBrowserHost
	if host == "" {
		host = defaultCloudBrowserHost
	}

	params := url.Values{}
	if config == nil || !config.BasicAuth {
		params.Set("api_key", c.key)
	}

	if config != nil {
		if config.ProxyPool != "" {
			params.Set("proxy_pool", config.ProxyPool)
		}
		if config.OS != "" {
			params.Set("os", config.OS)
		}
		if config.Country != "" {
			params.Set("country", config.Country)
		}
		if config.Lang != "" {
			params.Set("lang", config.Lang)
		}
		if len(config.Languages) > 0 {
			params.Set("languages", strings.Join(config.Languages, ","))
		}
		if len(config.Extensions) > 0 {
			params.Set("extensions", strings.Join(config.Extensions, ","))
		}
		if config.Session != "" {
			params.Set("session", config.Session)
		}
		if config.ShareCDP {
			params.Set("share_cdp", "true")
		}
		if config.Timeout > 0 {
			params.Set("timeout", fmt.Sprintf("%d", config.Timeout))
		}
		if config.BlockImages {
			params.Set("block_images", "true")
		}
		if config.BlockStyles {
			params.Set("block_styles", "true")
		}
		if config.BlockFonts {
			params.Set("block_fonts", "true")
		}
		if config.BlockMedia {
			params.Set("block_media", "true")
		}
		if config.Screenshot {
			params.Set("screenshot", "true")
		}
		if config.Cache {
			params.Set("cache", "true")
		}
		if config.Blacklist {
			params.Set("blacklist", "true")
		}
		if config.Debug {
			params.Set("debug", "true")
		}
		if config.Resolution != "" {
			params.Set("resolution", config.Resolution)
		}
		if p := config.NetworkPolicy; p != nil && (len(p.Allow) > 0 || len(p.Block) > 0) {
			encoded, _ := json.Marshal(p) // NetworkPolicy contains only lists of strings.
			params.Set("network_policy", string(encoded))
		}
		if config.TargetURL != "" {
			params.Set("target_url", config.TargetURL)
		}
		if config.BrowserBrand != "" {
			params.Set("browser_brand", config.BrowserBrand)
		}
		if config.BYOPProxy != "" {
			params.Set("byop_proxy", config.BYOPProxy)
		}
		if config.EnableMCP {
			params.Set("enable_mcp", "true")
		}
		if config.SolveCaptcha {
			params.Set("solve_captcha", "true")
		}
		if config.Vault != "" {
			params.Set("vault", config.Vault)
		}
		if config.VaultKey != "" {
			// VaultKey is sensitive material; it is forwarded on the
			// wss:// URL exactly as supplied and is never logged or
			// persisted by the SDK.
			params.Set("vault_key", config.VaultKey)
		}
		if config.EnableVNC {
			params.Set("enable_vnc", "true")
		}
		if config.VNCPassword != "" {
			params.Set("vnc_password", config.VNCPassword)
		}
		if config.EnableRTC {
			params.Set("enable_rtc", "true")
		}
		if config.RTCUsername != "" {
			params.Set("rtc_username", config.RTCUsername)
		}
		if config.RTCPassword != "" {
			params.Set("rtc_password", config.RTCPassword)
		}
		if len(config.HITLAllowedNetworks) > 0 {
			params.Set("hitl_allowed_networks", strings.Join(config.HITLAllowedNetworks, ","))
		}
		if config.DownloadsStream {
			params.Set("downloads_stream", "true")
		}
	}

	// Normalize `host` to a wss:// URL regardless of the scheme the caller
	// configured. Accepted input schemes: https:// (default), wss://, ws://,
	// http:// (self-hosted stacks). An http:// host maps to ws://, for stacks that do not
	// carry a real TLS cert on the browser service.
	hostNoScheme := host
	var wsScheme string
	switch {
	case strings.HasPrefix(host, "wss://"):
		hostNoScheme = strings.TrimPrefix(host, "wss://")
		wsScheme = "wss"
	case strings.HasPrefix(host, "ws://"):
		hostNoScheme = strings.TrimPrefix(host, "ws://")
		wsScheme = "ws"
	case strings.HasPrefix(host, "https://"):
		hostNoScheme = strings.TrimPrefix(host, "https://")
		wsScheme = "wss"
	case strings.HasPrefix(host, "http://"):
		hostNoScheme = strings.TrimPrefix(host, "http://")
		wsScheme = "ws"
	default:
		wsScheme = "wss"
	}
	return fmt.Sprintf("%s://%s?%s", wsScheme, hostNoScheme, params.Encode())
}

// UnblockConfig configures an unblock request.
type UnblockConfig struct {
	URL            string `json:"url"`
	Country        string `json:"country,omitempty"`
	OS             string `json:"os,omitempty"`              // Fingerprint OS: linux, windows, macos, android, iphone, ipad
	BrowserBrand   string `json:"browser_brand,omitempty"`   // Fingerprint browser brand: chrome, edge, brave, opera
	Session        string `json:"session,omitempty"`         // Named session for reconnection — reuses an existing unblocker session and disables auto-close
	Timeout        int    `json:"timeout,omitempty"`         // Navigation timeout in seconds
	BrowserTimeout int    `json:"browser_timeout,omitempty"` // Browser session timeout in seconds
	EnableMCP      bool   `json:"enable_mcp,omitempty"`      // Enable MCP support in the browser
	Debug          bool   `json:"debug,omitempty"`           // Record the session for replay via CloudBrowserPlayback / CloudBrowserVideo
}

// UnblockResult is the response from the /unblock endpoint.
type UnblockResult struct {
	WSURL       string `json:"ws_url"`
	SessionID   string `json:"session_id"`
	RunID       string `json:"run_id"`
	MCPEndpoint string `json:"mcp_endpoint,omitempty"` // MCP streamable-HTTP endpoint (only when EnableMCP=true)
}

// cloudBrowserRESTHost returns the configured cloud browser host normalized to
// an https:// / http:// form suitable for REST calls. Callers typically
// configure a `wss://` / `ws://` host (the CDP websocket entry point); the
// REST endpoints (`/unblock`, `/session/.../stop`, `/extension`) live on the
// same host under the matching http scheme.
func (c *Client) cloudBrowserRESTHost() string {
	host := c.cloudBrowserHost
	if host == "" {
		host = defaultCloudBrowserHost
	}
	switch {
	case strings.HasPrefix(host, "wss://"):
		return "https://" + strings.TrimPrefix(host, "wss://")
	case strings.HasPrefix(host, "ws://"):
		return "http://" + strings.TrimPrefix(host, "ws://")
	default:
		return host
	}
}

// CloudBrowserUnblock bypasses anti-bot protection and returns a WebSocket URL
// to a browser with cookies/state pre-loaded.
func (c *Client) CloudBrowserUnblock(config UnblockConfig) (*UnblockResult, error) {
	host := c.cloudBrowserRESTHost()
	reqURL := fmt.Sprintf("%s/unblock?key=%s", host, url.QueryEscape(c.key))

	body, err := json.Marshal(config)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal unblock config: %w", err)
	}

	req, err := http.NewRequest(http.MethodPost, reqURL, strings.NewReader(string(body)))
	if err != nil {
		return nil, fmt.Errorf("failed to create unblock request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", sdkUserAgent)

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("unblock request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read unblock response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unblock failed with status %d: %s", resp.StatusCode, string(respBody))
	}

	var result UnblockResult
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("failed to parse unblock response: %w", err)
	}

	return &result, nil
}

// CloudBrowserSessionStop terminates a browser session. It is sent once: a stop that went through answers 404 when it
// is sent again.
func (c *Client) CloudBrowserSessionStop(sessionID string) error {
	segment, err := c.idSegment(sessionID)
	if err != nil {
		return err
	}
	return c.cloudBrowserDoJSON(http.MethodPost, "/session/"+segment+"/stop", "stop", nil)
}

// CloudBrowserPlayback returns debug recording metadata for a given run ID.
// The response carries `available`, `status` (one of `ready`, `uploading`,
// `unavailable`, `disabled`), `metadata`, `video_url`, and `retry_after_ms`.
func (c *Client) CloudBrowserPlayback(runID string) (map[string]interface{}, error) {
	host := c.cloudBrowserRESTHost()
	segment, err := c.idSegment(runID)
	if err != nil {
		return nil, err
	}
	reqURL := fmt.Sprintf("%s/run/%s/playback?key=%s", host, segment, url.QueryEscape(c.key))

	req, err := http.NewRequest(http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create playback request: %w", err)
	}
	req.Header.Set("User-Agent", sdkUserAgent)

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("playback request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("playback failed with status %d: %s", resp.StatusCode, string(body))
	}

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode playback response: %w", err)
	}
	return result, nil
}

// CloudBrowserWaitForPlayback polls the playback endpoint until the recording
// resolves to a terminal state (`ready` or `unavailable`) or the timeout
// elapses. It honours the server's `retry_after_ms` hint when present, and
// falls back to fallbackInterval otherwise. Pass timeout == 0 to fall back to
// 3 minutes; fallbackInterval == 0 falls back to 3 seconds.
func (c *Client) CloudBrowserWaitForPlayback(runID string, timeout, fallbackInterval time.Duration) (map[string]interface{}, error) {
	if timeout <= 0 {
		timeout = 3 * time.Minute
	}
	if fallbackInterval <= 0 {
		fallbackInterval = 3 * time.Second
	}
	deadline := time.Now().Add(timeout)
	for {
		playback, err := c.CloudBrowserPlayback(runID)
		if err != nil {
			return nil, err
		}
		status, _ := playback["status"].(string)
		if status != "uploading" {
			return playback, nil
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return playback, nil
		}
		var sleep time.Duration
		if raw, ok := playback["retry_after_ms"]; ok {
			if ms, ok := raw.(float64); ok && ms > 0 {
				sleep = time.Duration(ms) * time.Millisecond
			}
		}
		if sleep <= 0 {
			sleep = fallbackInterval
		}
		if sleep > remaining {
			sleep = remaining
		}
		time.Sleep(sleep)
	}
}

// CloudBrowserVideo downloads a debug session recording video.
// Returns the raw video bytes (webm format).
func (c *Client) CloudBrowserVideo(runID string) ([]byte, error) {
	host := c.cloudBrowserRESTHost()
	segment, err := c.idSegment(runID)
	if err != nil {
		return nil, err
	}
	reqURL := fmt.Sprintf("%s/run/%s/video?key=%s", host, segment, url.QueryEscape(c.key))

	req, err := http.NewRequest(http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create video request: %w", err)
	}
	req.Header.Set("User-Agent", sdkUserAgent)

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("video request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("video download failed with status %d: %s", resp.StatusCode, string(body))
	}

	return io.ReadAll(resp.Body)
}

// CloudBrowserSessions lists all running Cloud Browser sessions.
func (c *Client) CloudBrowserSessions() (map[string]interface{}, error) {
	host := c.cloudBrowserRESTHost()
	reqURL := fmt.Sprintf("%s/sessions?key=%s", host, url.QueryEscape(c.key))

	req, err := http.NewRequest(http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create sessions request: %w", err)
	}
	req.Header.Set("User-Agent", sdkUserAgent)

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("sessions request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("sessions list failed with status %d: %s", resp.StatusCode, string(body))
	}

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode sessions response: %w", err)
	}
	return result, nil
}

// CloudBrowserSession is one running Cloud Browser session.
type CloudBrowserSession struct {
	SessionID   string            `json:"session_id"`
	RunID       string            `json:"run_id"`
	ProxyPool   string            `json:"proxy_pool"`
	StartTime   time.Time         `json:"start_time"`
	RuntimeMs   int64             `json:"runtime_ms"`
	Timeout     int               `json:"timeout"`
	AttachedBy  string            `json:"attached_by,omitempty"`
	AttachedAt  time.Time         `json:"attached_at,omitzero"`
	Env         string            `json:"env,omitempty"`
	Project     string            `json:"project,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"`
	StopURL     string            `json:"stop_url,omitempty"`
	MCPEndpoint string            `json:"mcp_endpoint,omitempty"`
	VNCEnabled  bool              `json:"vnc_enabled,omitempty"`
	RTCEnabled  bool              `json:"rtc_enabled,omitempty"`
	// VNCPassword is the salted form "<project_salt>-<vnc_password>".
	VNCPassword   string `json:"vnc_password,omitempty"`
	RTCUsername   string `json:"rtc_username,omitempty"`
	RTCPassword   string `json:"rtc_password,omitempty"`
	BandwidthUp   int64  `json:"bandwidth_up"`
	BandwidthDown int64  `json:"bandwidth_down"`
}

// CloudBrowserRunInfo is a Cloud Browser run: its state ("running" or "finished"), its time and bandwidth, and the
// API credits it costs (so far, while it runs).
type CloudBrowserRunInfo struct {
	RunID         string    `json:"run_id"`
	State         string    `json:"state"`
	StartTime     time.Time `json:"start_time,omitzero"`
	EndTime       time.Time `json:"end_time,omitzero"`
	RuntimeMs     uint64    `json:"runtime_ms"`
	BandwidthUp   uint64    `json:"bandwidth_up"`
	BandwidthDown uint64    `json:"bandwidth_down"`
	ProxyPool     string    `json:"proxy_pool"`
	SessionID     string    `json:"session_id,omitempty"`
	Success       bool      `json:"success"`
	ErrorCode     string    `json:"error_code,omitempty"`
	APICredits    uint32    `json:"api_credits"`
	NavigatedURLs []string  `json:"navigated_urls,omitempty"`
	FirstURL      string    `json:"first_url,omitempty"`
}

// CloudBrowserStopResult is the answer to a run's stop.
type CloudBrowserStopResult struct {
	Success   bool   `json:"success"`
	RunID     string `json:"run_id"`
	SessionID string `json:"session_id"`
	Message   string `json:"message"`
}

// CloudBrowserSession returns one running session of the key's project and environment.
func (c *Client) CloudBrowserSession(sessionID string) (*CloudBrowserSession, error) {
	var result CloudBrowserSession
	segment, err := c.idSegment(sessionID)
	if err != nil {
		return nil, err
	}
	if err := c.cloudBrowserDoJSON(http.MethodGet, "/session/"+segment, "session", &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// CloudBrowserRunInfo returns a run's state, its time and bandwidth, and the API credits it costs.
func (c *Client) CloudBrowserRunInfo(runID string) (*CloudBrowserRunInfo, error) {
	var result CloudBrowserRunInfo
	segment, err := c.idSegment(runID)
	if err != nil {
		return nil, err
	}
	if err := c.cloudBrowserDoJSON(http.MethodGet, "/run/"+segment+"/info", "run info", &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// CloudBrowserRunStop terminates a run. A stop that already went through answers 404.
func (c *Client) CloudBrowserRunStop(runID string) (*CloudBrowserStopResult, error) {
	var result CloudBrowserStopResult
	segment, err := c.idSegment(runID)
	if err != nil {
		return nil, err
	}
	if err := c.cloudBrowserDoJSON(http.MethodPost, "/run/"+segment+"/stop", "run stop", &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// cloudBrowserDoJSON sends one request to the Cloud Browser API, once, and decodes its 200 answer into out, when out
// is not nil: a call whose answer the caller does not get passes nil.
func (c *Client) cloudBrowserDoJSON(method, path, op string, out any) error {
	reqURL := fmt.Sprintf("%s%s?key=%s", c.cloudBrowserRESTHost(), path, url.QueryEscape(c.key))

	req, err := http.NewRequest(method, reqURL, nil)
	if err != nil {
		return fmt.Errorf("failed to create %s request: %w", op, err)
	}
	req.Header.Set("User-Agent", sdkUserAgent)

	resp, err := c.do(req)
	if err != nil {
		return fmt.Errorf("%s request failed: %w", op, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("%s failed with status %d: %s", op, resp.StatusCode, string(body))
	}

	if out == nil {
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("failed to decode %s response: %w", op, err)
	}
	return nil
}

// CloudBrowserExtensionList lists all browser extensions for the account.
func (c *Client) CloudBrowserExtensionList() (map[string]interface{}, error) {
	host := c.cloudBrowserRESTHost()
	reqURL := fmt.Sprintf("%s/extension?key=%s", host, url.QueryEscape(c.key))

	req, err := http.NewRequest(http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create extension list request: %w", err)
	}
	req.Header.Set("User-Agent", sdkUserAgent)

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("extension list request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("extension list failed with status %d: %s", resp.StatusCode, string(body))
	}

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode extension list response: %w", err)
	}
	return result, nil
}

// CloudBrowserExtensionGet returns details of a specific extension.
func (c *Client) CloudBrowserExtensionGet(extensionID string) (map[string]interface{}, error) {
	host := c.cloudBrowserRESTHost()
	segment, err := c.idSegment(extensionID)
	if err != nil {
		return nil, err
	}
	reqURL := fmt.Sprintf("%s/extension/%s?key=%s", host, segment, url.QueryEscape(c.key))

	req, err := http.NewRequest(http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create extension get request: %w", err)
	}
	req.Header.Set("User-Agent", sdkUserAgent)

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("extension get request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("extension get failed with status %d: %s", resp.StatusCode, string(body))
	}

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode extension get response: %w", err)
	}
	return result, nil
}

// CloudBrowserExtensionUpload uploads a browser extension from a local .zip or .crx file.
func (c *Client) CloudBrowserExtensionUpload(filePath string) (map[string]interface{}, error) {
	host := c.cloudBrowserRESTHost()
	reqURL := fmt.Sprintf("%s/extension?key=%s", host, url.QueryEscape(c.key))

	file, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf("failed to open extension file: %w", err)
	}
	defer file.Close()

	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	part, err := writer.CreateFormFile("file", filepath.Base(filePath))
	if err != nil {
		return nil, fmt.Errorf("failed to create form file: %w", err)
	}
	if _, err := io.Copy(part, file); err != nil {
		return nil, fmt.Errorf("failed to copy file data: %w", err)
	}
	writer.Close()

	req, err := http.NewRequest(http.MethodPost, reqURL, &buf)
	if err != nil {
		return nil, fmt.Errorf("failed to create upload request: %w", err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("User-Agent", sdkUserAgent)

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("upload request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("extension upload failed with status %d: %s", resp.StatusCode, string(body))
	}

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode upload response: %w", err)
	}
	return result, nil
}

// CloudBrowserExtensionDelete deletes a browser extension by ID.
func (c *Client) CloudBrowserExtensionDelete(extensionID string) (map[string]interface{}, error) {
	host := c.cloudBrowserRESTHost()
	segment, err := c.idSegment(extensionID)
	if err != nil {
		return nil, err
	}
	reqURL := fmt.Sprintf("%s/extension/%s?key=%s", host, segment, url.QueryEscape(c.key))

	req, err := http.NewRequest(http.MethodDelete, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create extension delete request: %w", err)
	}
	req.Header.Set("User-Agent", sdkUserAgent)

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("extension delete request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("extension delete failed with status %d: %s", resp.StatusCode, string(body))
	}

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode delete response: %w", err)
	}
	return result, nil
}

// ----------------------------------------------------------------------
// Cloud Browser Credential Vault — CRUD
//
// The vault stores per-origin credentials (passwords, passkeys, cookies,
// TOTP seeds) that the Cloud Browser injects via CDP at session attach
// time. Every vault is end-to-end encrypted under a customer-held key
// generated on POST /vault and returned exactly once. The API never
// persists the key — clients must store it locally.
//
// Security contract for the SDK:
//
//   - The vault key (`vaultKey`, `currentVaultKey`) MUST NEVER appear in
//     log output, error messages, panic traces, or breadcrumbs. The
//     wrappers below pass it straight to the X-Vault-Key header without
//     interpolation. If a request fails, only the response status and
//     server-supplied message are surfaced — the header value is not
//     reflected.
//   - Server-encrypted item blobs are returned by GET /vault/{id}/item
//     (no plaintext); they are useless without the customer-held key.
//
// The `vaultErrorf` helper centralises error formatting and exists so
// that any future "include request context" patches stay key-free.
// ----------------------------------------------------------------------

// vaultErrorf formats a vault REST error without ever embedding the
// caller's vault key. It accepts the operation label, the HTTP status,
// and the server-supplied response body — never the header value.
func vaultErrorf(op string, status int, body []byte) error {
	return fmt.Errorf("vault %s failed with status %d: %s", op, status, string(body))
}

// CloudBrowserVaultCreate creates a new credential vault.
//
// The response includes a freshly minted base64 32-byte vault key under
// the `key` field. The server emits this exactly once — callers MUST
// store it locally. It is required for any subsequent item read/write
// or for vault rotation.
func (c *Client) CloudBrowserVaultCreate(name, description string) (map[string]interface{}, error) {
	host := c.cloudBrowserRESTHost()
	reqURL := fmt.Sprintf("%s/vault?key=%s", host, url.QueryEscape(c.key))

	body, err := json.Marshal(map[string]string{"name": name, "description": description})
	if err != nil {
		return nil, fmt.Errorf("failed to marshal vault create body: %w", err)
	}

	req, err := http.NewRequest(http.MethodPost, reqURL, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("failed to create vault create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", sdkUserAgent)

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("vault create request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, vaultErrorf("create", resp.StatusCode, respBody)
	}

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode vault create response: %w", err)
	}
	return result, nil
}

// CloudBrowserVaultList returns every vault visible to the API key in
// the current project + environment. Response shape: {vaults: [...]}.
func (c *Client) CloudBrowserVaultList() (map[string]interface{}, error) {
	host := c.cloudBrowserRESTHost()
	reqURL := fmt.Sprintf("%s/vault?key=%s", host, url.QueryEscape(c.key))

	req, err := http.NewRequest(http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create vault list request: %w", err)
	}
	req.Header.Set("User-Agent", sdkUserAgent)

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("vault list request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, vaultErrorf("list", resp.StatusCode, respBody)
	}

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode vault list response: %w", err)
	}
	return result, nil
}

// CloudBrowserVaultGet returns the metadata for one vault.
// No secret material is included in the response.
func (c *Client) CloudBrowserVaultGet(vaultID string) (map[string]interface{}, error) {
	host := c.cloudBrowserRESTHost()
	segment, err := c.idSegment(vaultID)
	if err != nil {
		return nil, err
	}
	reqURL := fmt.Sprintf("%s/vault/%s?key=%s", host, segment, url.QueryEscape(c.key))

	req, err := http.NewRequest(http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create vault get request: %w", err)
	}
	req.Header.Set("User-Agent", sdkUserAgent)

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("vault get request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, vaultErrorf("get", resp.StatusCode, respBody)
	}

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode vault get response: %w", err)
	}
	return result, nil
}

// CloudBrowserVaultUpdate patches a vault's metadata. Empty-string args
// are treated as "no change" and omitted from the wire payload — pass
// only the fields you want to overwrite.
func (c *Client) CloudBrowserVaultUpdate(vaultID string, name, description string) (map[string]interface{}, error) {
	host := c.cloudBrowserRESTHost()
	segment, err := c.idSegment(vaultID)
	if err != nil {
		return nil, err
	}
	reqURL := fmt.Sprintf("%s/vault/%s?key=%s", host, segment, url.QueryEscape(c.key))

	patch := map[string]string{}
	if name != "" {
		patch["name"] = name
	}
	if description != "" {
		patch["description"] = description
	}
	body, err := json.Marshal(patch)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal vault update body: %w", err)
	}

	req, err := http.NewRequest(http.MethodPatch, reqURL, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("failed to create vault update request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", sdkUserAgent)

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("vault update request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, vaultErrorf("update", resp.StatusCode, respBody)
	}

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode vault update response: %w", err)
	}
	return result, nil
}

// CloudBrowserVaultDelete removes a vault and every item it holds.
// Cannot be reversed.
func (c *Client) CloudBrowserVaultDelete(vaultID string) (map[string]interface{}, error) {
	host := c.cloudBrowserRESTHost()
	segment, err := c.idSegment(vaultID)
	if err != nil {
		return nil, err
	}
	reqURL := fmt.Sprintf("%s/vault/%s?key=%s", host, segment, url.QueryEscape(c.key))

	req, err := http.NewRequest(http.MethodDelete, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create vault delete request: %w", err)
	}
	req.Header.Set("User-Agent", sdkUserAgent)

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("vault delete request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, vaultErrorf("delete", resp.StatusCode, respBody)
	}

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode vault delete response: %w", err)
	}
	return result, nil
}

// CloudBrowserVaultRotate rotates the vault key. The OLD key MUST be
// supplied as currentVaultKey — the API uses it to decrypt every item
// and rewraps each per-row DEK under a freshly generated key, returned
// exactly once in the `key` field of the response. After this call the
// old key cannot read any item in the vault.
//
// currentVaultKey is forwarded as the X-Vault-Key header. It is NEVER
// logged, included in error messages, or echoed back via Recorder
// breadcrumbs — see the security contract at the top of this section.
func (c *Client) CloudBrowserVaultRotate(vaultID, currentVaultKey string) (map[string]interface{}, error) {
	host := c.cloudBrowserRESTHost()
	segment, err := c.idSegment(vaultID)
	if err != nil {
		return nil, err
	}
	reqURL := fmt.Sprintf("%s/vault/%s/rotate?key=%s", host, segment, url.QueryEscape(c.key))

	req, err := http.NewRequest(http.MethodPost, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create vault rotate request: %w", err)
	}
	req.Header.Set("User-Agent", sdkUserAgent)
	req.Header.Set("X-Vault-Key", currentVaultKey)

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("vault rotate request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, vaultErrorf("rotate", resp.StatusCode, respBody)
	}

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode vault rotate response: %w", err)
	}
	return result, nil
}

// CloudBrowserVaultItemList returns every item in a vault.
//
// The server returns metadata + the envelope-encrypted secret_blob —
// plaintext secrets are not exposed by this endpoint and never reach
// the SDK. To read plaintext, the dashboard performs WebCrypto on the
// blob locally with the customer-held vault key.
func (c *Client) CloudBrowserVaultItemList(vaultID string) (map[string]interface{}, error) {
	host := c.cloudBrowserRESTHost()
	segment, err := c.idSegment(vaultID)
	if err != nil {
		return nil, err
	}
	reqURL := fmt.Sprintf("%s/vault/%s/item?key=%s", host, segment, url.QueryEscape(c.key))

	req, err := http.NewRequest(http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create vault item list request: %w", err)
	}
	req.Header.Set("User-Agent", sdkUserAgent)

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("vault item list request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, vaultErrorf("item list", resp.StatusCode, respBody)
	}

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode vault item list response: %w", err)
	}
	return result, nil
}

// CloudBrowserVaultItemCreate adds a credential to a vault. The item
// payload follows the controller's typed shape:
//
//	map[string]interface{}{
//	    "type":   "password",
//	    "label":  "web-scraping.dev test",
//	    "origin": "https://web-scraping.dev/password-manager-test",
//	    "username": "user123",
//	    "secret": map[string]interface{}{"password": "password"},
//	}
//
// vaultKey is forwarded as the X-Vault-Key header. Treat it as secret
// material — the SDK will not log it.
func (c *Client) CloudBrowserVaultItemCreate(vaultID, vaultKey string, item map[string]interface{}) (map[string]interface{}, error) {
	host := c.cloudBrowserRESTHost()
	segment, err := c.idSegment(vaultID)
	if err != nil {
		return nil, err
	}
	reqURL := fmt.Sprintf("%s/vault/%s/item?key=%s", host, segment, url.QueryEscape(c.key))

	body, err := json.Marshal(item)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal vault item body: %w", err)
	}

	req, err := http.NewRequest(http.MethodPost, reqURL, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("failed to create vault item create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", sdkUserAgent)
	req.Header.Set("X-Vault-Key", vaultKey)

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("vault item create request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, vaultErrorf("item create", resp.StatusCode, respBody)
	}

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode vault item create response: %w", err)
	}
	return result, nil
}

// CloudBrowserVaultItemUpdate patches a vault item.
//
// Pass vaultKey only when the patch includes secret rotation — i.e. a
// non-nil "secret" key in `patch`. For metadata-only patches (label,
// origin, username), pass an empty string and the X-Vault-Key header
// is not sent.
func (c *Client) CloudBrowserVaultItemUpdate(vaultID, itemID, vaultKey string, patch map[string]interface{}) (map[string]interface{}, error) {
	host := c.cloudBrowserRESTHost()
	vaultSegment, err := c.idSegment(vaultID)
	if err != nil {
		return nil, err
	}
	itemSegment, err := c.idSegment(itemID)
	if err != nil {
		return nil, err
	}
	reqURL := fmt.Sprintf("%s/vault/%s/item/%s?key=%s",
		host, vaultSegment, itemSegment, url.QueryEscape(c.key))

	body, err := json.Marshal(patch)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal vault item patch: %w", err)
	}

	req, err := http.NewRequest(http.MethodPatch, reqURL, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("failed to create vault item update request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", sdkUserAgent)
	if vaultKey != "" {
		req.Header.Set("X-Vault-Key", vaultKey)
	}

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("vault item update request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, vaultErrorf("item update", resp.StatusCode, respBody)
	}

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode vault item update response: %w", err)
	}
	return result, nil
}

// CloudBrowserVaultItemDelete removes a single item from a vault.
// No vault key is required — the row is dropped without decryption.
func (c *Client) CloudBrowserVaultItemDelete(vaultID, itemID string) (map[string]interface{}, error) {
	host := c.cloudBrowserRESTHost()
	vaultSegment, err := c.idSegment(vaultID)
	if err != nil {
		return nil, err
	}
	itemSegment, err := c.idSegment(itemID)
	if err != nil {
		return nil, err
	}
	reqURL := fmt.Sprintf("%s/vault/%s/item/%s?key=%s",
		host, vaultSegment, itemSegment, url.QueryEscape(c.key))

	req, err := http.NewRequest(http.MethodDelete, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create vault item delete request: %w", err)
	}
	req.Header.Set("User-Agent", sdkUserAgent)

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("vault item delete request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, vaultErrorf("item delete", resp.StatusCode, respBody)
	}

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode vault item delete response: %w", err)
	}
	return result, nil
}

// ----------------------------------------------------------------------
// Cloud Browser Credential Vault — linked service (1Password)
//
// A vault is either `manual` (operator-entered items) or
// `linked_service`: a read-only mirror of an upstream secret manager,
// refreshed by the server from a service-account token sealed under the
// customer key like any other item. The five calls below are the whole
// operator surface — link, update, unlink, force a sync, probe
// credentials. Mirrored items are read through
// CloudBrowserVaultItemList and are not writable by the item endpoints.
//
// The security contract of the CRUD section applies unchanged: neither
// the vault key nor the provider's service-account token is ever logged,
// echoed, or embedded in an error — vaultErrorf takes the response body
// only.
// ----------------------------------------------------------------------

// CloudBrowserLinkedService is the provider discriminator of a linked vault.
// The server keys its decoder on these values; anything else is refused with
// 400 and never stored.
type CloudBrowserLinkedService string

const (
	// LinkedServiceOnePassword is the only provider the server registers today.
	LinkedServiceOnePassword CloudBrowserLinkedService = "1password"
	// LinkedServiceUnset is accepted only by CloudBrowserVaultServiceTest, where
	// the server picks the provider for a candidate-token probe. POST /service
	// has no default and rejects it.
	LinkedServiceUnset CloudBrowserLinkedService = ""
)

// vaultServiceDataWire copies a linked_service_data document without
// token_item_id. The server binds the id of the blob item it seals the
// token into and ignores whatever the body carries on both POST and
// PATCH, so forwarding the field would suggest a caller can redirect the
// token lookup. Copied rather than deleted in place: the caller's map is
// not ours to mutate.
func vaultServiceDataWire(data map[string]interface{}) map[string]interface{} {
	wire := make(map[string]interface{}, len(data))
	for k, v := range data {
		if k == "token_item_id" {
			continue
		}
		wire[k] = v
	}
	return wire
}

// CloudBrowserVaultServiceLink links a manual vault to an external secret
// manager and turns it into a mirror. linkedService is required: this route
// has no server-side default, so LinkedServiceUnset is rejected.
//
// serviceData carries the non-secret selection rules; vault_id or
// vault_name is required, the rest are optional:
//
//	map[string]interface{}{
//	    "vault_name":   "scrapfly-ci",
//	    "title_filter": "prod-*",
//	    "tags":         []string{"scrapfly"},
//	    "sync_mode":    "on_session", // or "manual"
//	    "sync_ttl_s":   900,
//	}
//
// token is the provider's service-account token. vaultKey is mandatory
// here because the token is sealed under it and the server verifies the
// key first: a well-formed wrong key would link the vault and leave a
// token every later sync fails to open. Both are secret material — the
// SDK does not log either.
//
// A vault that is already linked, or that still holds rows owned by a
// service, is refused (409).
func (c *Client) CloudBrowserVaultServiceLink(vaultID, vaultKey string, linkedService CloudBrowserLinkedService, token string, serviceData map[string]interface{}) (map[string]interface{}, error) {
	host := c.cloudBrowserRESTHost()
	segment, err := c.idSegment(vaultID)
	if err != nil {
		return nil, err
	}
	reqURL := fmt.Sprintf("%s/vault/%s/service?key=%s", host, segment, url.QueryEscape(c.key))

	body, err := json.Marshal(map[string]interface{}{
		"linked_service":      linkedService,
		"token":               token,
		"linked_service_data": vaultServiceDataWire(serviceData),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to marshal vault service link body: %w", err)
	}

	req, err := http.NewRequest(http.MethodPost, reqURL, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("failed to create vault service link request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", sdkUserAgent)
	req.Header.Set("X-Vault-Key", vaultKey)

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("vault service link request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, vaultErrorf("service link", resp.StatusCode, respBody)
	}

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode vault service link response: %w", err)
	}
	return result, nil
}

// CloudBrowserVaultServiceUpdate patches an existing link. serviceData
// replaces the stored selection document wholesale — send the whole
// document, not a delta.
//
// Pass token only to rotate the service-account token; vaultKey is then
// required, the same way CloudBrowserVaultItemUpdate requires it for a
// secret rotation. For a metadata-only update pass both as "" and no
// X-Vault-Key header is sent.
//
// linkedService is not a parameter: the server re-decodes against the
// vault's stored discriminator, so a link's provider cannot be switched in
// place — unlink and link again.
func (c *Client) CloudBrowserVaultServiceUpdate(vaultID, vaultKey, token string, serviceData map[string]interface{}) (map[string]interface{}, error) {
	host := c.cloudBrowserRESTHost()
	segment, err := c.idSegment(vaultID)
	if err != nil {
		return nil, err
	}
	reqURL := fmt.Sprintf("%s/vault/%s/service?key=%s", host, segment, url.QueryEscape(c.key))

	body, err := json.Marshal(map[string]interface{}{
		"token":               token,
		"linked_service_data": vaultServiceDataWire(serviceData),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to marshal vault service update body: %w", err)
	}

	req, err := http.NewRequest(http.MethodPatch, reqURL, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("failed to create vault service update request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", sdkUserAgent)
	if vaultKey != "" {
		req.Header.Set("X-Vault-Key", vaultKey)
	}

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("vault service update request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, vaultErrorf("service update", resp.StatusCode, respBody)
	}

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode vault service update response: %w", err)
	}
	return result, nil
}

// CloudBrowserVaultServiceUnlink drops the link and turns the vault back
// into a manual one.
//
// keepItems governs the mirrored rows only — the sealed service-account
// token is deleted either way. keepItems=false cannot be undone, which is
// why the server keeps the items when the flag is absent or unparseable;
// the SDK always writes the flag explicitly so an omission on the wire
// never decides it. No vault key: nothing is sealed or opened.
func (c *Client) CloudBrowserVaultServiceUnlink(vaultID string, keepItems bool) (map[string]interface{}, error) {
	host := c.cloudBrowserRESTHost()
	segment, err := c.idSegment(vaultID)
	if err != nil {
		return nil, err
	}
	reqURL := fmt.Sprintf("%s/vault/%s/service?key=%s&keep_items=%t",
		host, segment, url.QueryEscape(c.key), keepItems)

	req, err := http.NewRequest(http.MethodDelete, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create vault service unlink request: %w", err)
	}
	req.Header.Set("User-Agent", sdkUserAgent)

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("vault service unlink request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, vaultErrorf("service unlink", resp.StatusCode, respBody)
	}

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode vault service unlink response: %w", err)
	}
	return result, nil
}

// CloudBrowserVaultServiceSync forces a provider fetch and reconcile now,
// bypassing the sync TTL and the hour-long back-off a failed run leaves
// behind. The response is the flat report — imported, updated, deleted,
// skipped, unmirrored, status, warnings.
//
// vaultKey is required: the sealed service-account token is opened with
// it, and the server verifies the key before claiming the sync round.
//
// The server budget is 25s. This call runs under the client-wide timeout
// (160s, see New / NewWithHost), so a slow provider still returns the
// server's own report instead of a client-side cancel.
func (c *Client) CloudBrowserVaultServiceSync(vaultID, vaultKey string) (map[string]interface{}, error) {
	host := c.cloudBrowserRESTHost()
	segment, err := c.idSegment(vaultID)
	if err != nil {
		return nil, err
	}
	reqURL := fmt.Sprintf("%s/vault/%s/service/sync?key=%s", host, segment, url.QueryEscape(c.key))

	req, err := http.NewRequest(http.MethodPost, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create vault service sync request: %w", err)
	}
	req.Header.Set("User-Agent", sdkUserAgent)
	req.Header.Set("X-Vault-Key", vaultKey)

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("vault service sync request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, vaultErrorf("service sync", resp.StatusCode, respBody)
	}

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode vault service sync response: %w", err)
	}
	return result, nil
}

// CloudBrowserVaultServiceTest probes provider credentials without
// reading any secret: the response is {vaults_visible, item_count,
// warnings}, which is what fills an upstream-vault picker.
//
// linkedService and token are both optional. Pass a candidate token to
// probe before a link exists — the probe then ignores the stored
// selection rules and reports every vault the token can reach, and a
// LinkedServiceUnset discriminator is defaulted server-side. Pass
// LinkedServiceUnset and an empty token to probe with the token already
// sealed in the vault, which therefore has to be linked. vaultKey is
// always required: it is what opens that sealed token.
//
// Nothing is sent as a body when both fields are empty, so an empty probe
// cannot be read as a request to test an empty token.
//
// The server budget is 10s, inside the client-wide timeout.
func (c *Client) CloudBrowserVaultServiceTest(vaultID, vaultKey string, linkedService CloudBrowserLinkedService, token string) (map[string]interface{}, error) {
	host := c.cloudBrowserRESTHost()
	segment, err := c.idSegment(vaultID)
	if err != nil {
		return nil, err
	}
	reqURL := fmt.Sprintf("%s/vault/%s/service/test?key=%s", host, segment, url.QueryEscape(c.key))

	var payload io.Reader
	if linkedService != LinkedServiceUnset || token != "" {
		body, err := json.Marshal(map[string]string{"linked_service": string(linkedService), "token": token})
		if err != nil {
			return nil, fmt.Errorf("failed to marshal vault service test body: %w", err)
		}
		payload = bytes.NewReader(body)
	}

	req, err := http.NewRequest(http.MethodPost, reqURL, payload)
	if err != nil {
		return nil, fmt.Errorf("failed to create vault service test request: %w", err)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("User-Agent", sdkUserAgent)
	req.Header.Set("X-Vault-Key", vaultKey)

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("vault service test request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, vaultErrorf("service test", resp.StatusCode, respBody)
	}

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode vault service test response: %w", err)
	}
	return result, nil
}
