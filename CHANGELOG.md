# Changelog

## 2.0.0 (2027-01-01)

### Breaking changes

- **The module path is `github.com/scrapfly/go-scrapfly/v2`.** The name of the package stays `scrapfly`.
  To do: run `go get github.com/scrapfly/go-scrapfly/v2`, and add `/v2` to your imports:
  `github.com/scrapfly/go-scrapfly/v2` and `github.com/scrapfly/go-scrapfly/v2/scenario`. Then run `go mod tidy`.
- **`Scrape`, `Screenshot`, `Extract` and `CrawlsSearch` are sent again only when the connection was never made.** They
  were sent up to 3 times after a 5xx answer or a dropped connection too, so one call could be charged twice. A 5xx now
  returns at once, as an `*APIError` with the API's own message and code.
  To do: a passing 5xx or a dropped connection that the SDK hid is now returned to you. Send the call again where a
  second one does no harm.

  Over HTTP/1.1, Go's `net/http` may itself send the `GET` of `Scrape` or `Screenshot` once more when a reused
  connection drops before the answer. Over HTTP/2, which the default client asks for, it does not.

### Changed

- An error of the crawler wraps the `*APIError` of the answer beside `ErrCrawlerFailed`: `errors.As` finds its code and
  its status.

## 1.14.0 (2026-12-27)

### Added

- `CrawlerConfig.OrderedExtractionRules` sends the extraction rules of a crawl in the order of the list, where the map
  `ExtractionRules` sends them sorted by pattern. The two cannot be set together. `CrawlerExtractionRules` reads the
  JSON object of the rules in its order too.

## 1.13.0 (2026-12-27)

### Changed

- The API key is sent in the header `Authorization: Bearer`, no longer in the address of a request. It stays in the address
  of the Cloud Browser's WebSocket (`CloudBrowser`), in the addresses of the screenshots and attachments of a result, and
  in every request to a host whose address has a user name or through a `RoundTripper` other than an `*http.Transport`. A
  redirect to another domain no longer carries the header: give `NewWithHost` and `SetCloudBrowserHost` the final host.

### Fixed

- `Scrape` with the method `HEAD`: a page that answers a 2xx other than 200 is a result, a header the page repeats has all
  its values, joined with `, `, and a scrape with a webhook has the status `QUEUED`, `Success` false and the status code 0
  until it runs.
- `NewWithHost` no longer panics when `http.DefaultTransport` is not an `*http.Transport`: its client uses it, and
  `verifySSL` false returns an error. `verifySSL` false keeps the rest of the TLS configuration of
  `http.DefaultTransport`, and an `http.DefaultTransport` without `ForceAttemptHTTP2` reaches a host that speaks HTTP/2.

## 1.12.2 (2026-12-27)

### Fixed

- `Scrape` and `ScrapeProxified` follow the redirect of an `http://` host to the same address in `https://` again, a 301,
  302 or 303 only for a `GET` or `HEAD` without a body. Any other redirect is returned: give `NewWithHost` the final host.

## 1.12.1 (2026-12-27)

### Fixed

- `Scrape` and `ScrapeProxified` return the redirect of a scraped page instead of following it: a `HEAD` scrape has the
  page's 3xx in `Result.StatusCode`, a proxified one its 3xx and `Location`.

## 1.12.0 (2026-12-25)

### Added

- `ExtractionResult.JobUUID`: the job of an extraction with a webhook.

### Fixed

- `Extract` with a `Webhook` returns the queued job in `JobUUID`, with no data: the data goes to the webhook. The API's
  201 was returned as an error although the extraction was queued.

## 1.11.0 (2026-12-09)

### Added

- `CloudBrowserConfig.BasicAuth` sends the Cloud Browser API key in an `Authorization: Basic` header instead of the
  `api_key` query parameter: `CloudBrowserHeader(config)` (or `config.WebSocketHeader(apiKey)`) returns the header, and
  `CloudBrowser(config)` a URL without the key.
- `CloudBrowserSession(sessionID)`: one running Cloud Browser session of the key's project and environment, with its
  `RunID`, as a `CloudBrowserSession`.
- `CloudBrowserRunInfo(runID)`: a Cloud Browser run's state, its time and bandwidth, and the API credits it costs, as a
  `CloudBrowserRunInfo`.
- `CloudBrowserRunStop(runID)`: terminates a Cloud Browser run by its run id. It is sent once.

### Fixed

- `StartCrawl` sends the crawl create once: a retry after a 5xx or a dropped connection could start a second crawl of
  the same seed.
- Every call that puts an id into its path (an alert, a Cloud Browser session, run, extension, vault or vault item, a
  crawl, a schedule) returns an error wrapping the new `ErrInvalidID` before any request for an id of `"."` or `".."`:
  `CloudBrowserVaultItemDelete(vaultID, "..")` sent `DELETE /vault/{vaultID}/item/..`, which a server that resolves dot
  segments reads as `DELETE /vault/{vaultID}`. An empty id is refused before any request too: with `ErrInvalidID` by
  the Cloud Browser and schedule calls, which sent it as an empty segment, and with the error they already returned by
  the alert and crawl calls.
- `CloudBrowserSessionStop` puts the API's answer in the error it returns (`stop failed with status 404:
  {"error":"Session not found or already stopped"}`), as the other Cloud Browser calls do: the error and message of a
  refused stop were dropped.

## 1.10.0 (2026-12-04)

### Added

- The `axtree` format, a compact outline of the page's accessibility tree: `FormatAXTree` for a scrape (its options
  apply: `axtree:no_links,only_content`) and `CrawlerFormatAXTree` for a crawler's `ContentFormats` and the reads of its
  contents.

### Fixed

- A crawl's multipart contents are keyed by the format the API names for each part (`X-Scrapfly-Content-Format`), so
  two formats of one MIME type (`text` and `axtree`) no longer overwrite each other. A lone `text/plain` part is
  `axtree` when `axtree` is the only format asked.
- A `Content-Type` header of `ScrapeConfig.Headers` is read in any case of its name and value: a
  `Content-Type: application/json` given with `Data` is kept and the data sent as JSON, where it was encoded as a form
  under a second, lowercase `content-type` header.

## 1.9.0 (2026-11-30)

### Added

- `CloudBrowserConfig.ShareCDP` joins an existing named browser on a new tab.
- `CloudBrowserConfig.NetworkPolicy`, a `*NetworkPolicy`, allows or blocks domains (with their subdomains) and IP
  addresses for the session.
- `ScrapeConfig.Country` takes a comma-separated list, exclusions (`-us,-ca`) and weighted entries (`us:1,ca:2`).
  `ScreenshotConfig.Country` is documented as taking lists and exclusions.
- The stop reasons the API returns: `CrawlerStopBacklogEmpty`, `CrawlerStopRetryBacklogOnly`,
  `CrawlerStopMaxDurationReached`, `CrawlerStopTargetNotAllowed`, `CrawlerStopWebhookNotFound`,
  `CrawlerStopRemoteListFetchFailed`, `CrawlerStopRemoteListTooLarge`, `CrawlerStopWorkerInterrupted`,
  `CrawlerStopInternalError`, and `CrawlerStopWorkerInterruptedLegacy` for crawls stored with the misspelled value.
- A scrape error whose answer has no body of its own names the scrape's log: `APIError.APIResponse.UUID` and
  `APIResponse.Result.LogURL`, read from the `X-Scrapfly-Log` and `X-Scrapfly-Log-Url` headers. The result of a HEAD
  scrape carries them too.

### Changed

- `Scrape` and `ConcurrentScrape` refuse a config with a `JSScenario` and without `RenderJS` (`ErrScrapeConfig`).
  The scenario was left out of the request, and the page was scraped without it.
- `Extract` waits at least 165s and `CrawlArtifact` at least 300s; a longer client `Timeout`, or none, is kept.
- A request that fails its last try returns at once: it no longer waits a retry delay after it.
- go.mod requires `github.com/PuerkitoBio/goquery` v1.11.0, `github.com/google/jsonschema-go` v0.4.3 and
  `golang.org/x/net` v0.47.0.
- The module zip holds the Go source, go.mod, go.sum, the README and the license: no tests, docs, examples or scripts.

### Deprecated

- `CrawlerStopMaxDuration`: a stop on the duration limit is `CrawlerStopMaxDurationReached`.
- `CrawlerStopNoAPICreditLeft`: the API never returns it.
