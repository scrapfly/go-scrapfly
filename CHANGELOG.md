# Changelog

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
