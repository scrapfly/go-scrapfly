package scrapfly

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// callsOfAnID calls each method that puts an id into its path once with that id, its other arguments valid, so the id is
// what the method refuses. A method of two ids has a row for each. emptyIs is the error an empty id wraps: the alert
// calls refuse it with an error of their own, which wraps none.
var callsOfAnID = []struct {
	name    string
	call    func(c *Client, id string) error
	emptyIs error
}{
	{"GetAlert", func(c *Client, id string) error { _, err := c.GetAlert(id); return err }, nil},
	{"GetAlertSeries", func(c *Client, id string) error { _, err := c.GetAlertSeries(id, 60); return err }, nil},
	{"UpdateAlert", func(c *Client, id string) error {
		name := "renamed"
		_, err := c.UpdateAlert(id, AlertUpdateRequest{Name: &name})
		return err
	}, nil},
	{"DeleteAlert", func(c *Client, id string) error { _, err := c.DeleteAlert(id); return err }, nil},
	{"SnoozeAlert", func(c *Client, id string) error {
		_, err := c.SnoozeAlert(id, AlertSnoozeRequest{Minutes: 30})
		return err
	}, nil},
	{"UnsnoozeAlert", func(c *Client, id string) error { _, err := c.UnsnoozeAlert(id); return err }, nil},
	{"TestAlert", func(c *Client, id string) error { _, err := c.TestAlert(id); return err }, nil},

	{"CloudBrowserSessionStop", func(c *Client, id string) error { return c.CloudBrowserSessionStop(id) }, ErrInvalidID},
	{"CloudBrowserPlayback", func(c *Client, id string) error { _, err := c.CloudBrowserPlayback(id); return err }, ErrInvalidID},
	{"CloudBrowserVideo", func(c *Client, id string) error { _, err := c.CloudBrowserVideo(id); return err }, ErrInvalidID},
	{"CloudBrowserSession", func(c *Client, id string) error { _, err := c.CloudBrowserSession(id); return err }, ErrInvalidID},
	{"CloudBrowserRunInfo", func(c *Client, id string) error { _, err := c.CloudBrowserRunInfo(id); return err }, ErrInvalidID},
	{"CloudBrowserRunStop", func(c *Client, id string) error { _, err := c.CloudBrowserRunStop(id); return err }, ErrInvalidID},
	{"CloudBrowserExtensionGet", func(c *Client, id string) error { _, err := c.CloudBrowserExtensionGet(id); return err }, ErrInvalidID},
	{"CloudBrowserExtensionDelete", func(c *Client, id string) error { _, err := c.CloudBrowserExtensionDelete(id); return err }, ErrInvalidID},
	{"CloudBrowserVaultGet", func(c *Client, id string) error { _, err := c.CloudBrowserVaultGet(id); return err }, ErrInvalidID},
	{"CloudBrowserVaultUpdate", func(c *Client, id string) error {
		_, err := c.CloudBrowserVaultUpdate(id, "name", "description")
		return err
	}, ErrInvalidID},
	{"CloudBrowserVaultDelete", func(c *Client, id string) error { _, err := c.CloudBrowserVaultDelete(id); return err }, ErrInvalidID},
	{"CloudBrowserVaultRotate", func(c *Client, id string) error { _, err := c.CloudBrowserVaultRotate(id, "vault-key"); return err }, ErrInvalidID},
	{"CloudBrowserVaultItemList", func(c *Client, id string) error { _, err := c.CloudBrowserVaultItemList(id); return err }, ErrInvalidID},
	{"CloudBrowserVaultItemCreate", func(c *Client, id string) error {
		_, err := c.CloudBrowserVaultItemCreate(id, "vault-key", map[string]interface{}{"name": "login"})
		return err
	}, ErrInvalidID},
	{"CloudBrowserVaultItemUpdate of a vault", func(c *Client, id string) error {
		_, err := c.CloudBrowserVaultItemUpdate(id, "item-1", "vault-key", map[string]interface{}{"name": "login"})
		return err
	}, ErrInvalidID},
	{"CloudBrowserVaultItemUpdate of an item", func(c *Client, id string) error {
		_, err := c.CloudBrowserVaultItemUpdate("vault-1", id, "vault-key", map[string]interface{}{"name": "login"})
		return err
	}, ErrInvalidID},
	{"CloudBrowserVaultItemDelete of a vault", func(c *Client, id string) error {
		_, err := c.CloudBrowserVaultItemDelete(id, "item-1")
		return err
	}, ErrInvalidID},
	{"CloudBrowserVaultItemDelete of an item", func(c *Client, id string) error {
		_, err := c.CloudBrowserVaultItemDelete("vault-1", id)
		return err
	}, ErrInvalidID},
	{"CloudBrowserVaultServiceLink", func(c *Client, id string) error {
		_, err := c.CloudBrowserVaultServiceLink(id, "vault-key", LinkedServiceOnePassword, "token", nil)
		return err
	}, ErrInvalidID},
	{"CloudBrowserVaultServiceUpdate", func(c *Client, id string) error {
		_, err := c.CloudBrowserVaultServiceUpdate(id, "vault-key", "token", nil)
		return err
	}, ErrInvalidID},
	{"CloudBrowserVaultServiceUnlink", func(c *Client, id string) error {
		_, err := c.CloudBrowserVaultServiceUnlink(id, false)
		return err
	}, ErrInvalidID},
	{"CloudBrowserVaultServiceSync", func(c *Client, id string) error {
		_, err := c.CloudBrowserVaultServiceSync(id, "vault-key")
		return err
	}, ErrInvalidID},
	{"CloudBrowserVaultServiceTest", func(c *Client, id string) error {
		_, err := c.CloudBrowserVaultServiceTest(id, "vault-key", LinkedServiceOnePassword, "token")
		return err
	}, ErrInvalidID},

	{"CrawlStatus", func(c *Client, id string) error { _, err := c.CrawlStatus(id); return err }, ErrCrawlerConfig},
	{"CrawlURLs", func(c *Client, id string) error { _, err := c.CrawlURLs(id, nil); return err }, ErrCrawlerConfig},
	{"CrawlContentsJSON", func(c *Client, id string) error {
		_, err := c.CrawlContentsJSON(id, CrawlerFormatMarkdown, nil)
		return err
	}, ErrCrawlerConfig},
	{"CrawlContentsBatch", func(c *Client, id string) error {
		_, err := c.CrawlContentsBatch(id, []string{"https://web-scraping.dev/products"}, []CrawlerContentFormat{CrawlerFormatMarkdown})
		return err
	}, ErrCrawlerConfig},
	{"CrawlCancel", func(c *Client, id string) error { return c.CrawlCancel(id) }, ErrCrawlerConfig},
	{"CrawlRefreshNow", func(c *Client, id string) error { _, err := c.CrawlRefreshNow(id); return err }, ErrCrawlerConfig},
	{"CrawlRefreshSettings", func(c *Client, id string) error {
		enabled := true
		_, err := c.CrawlRefreshSettings(id, CrawlRefreshSettings{Enabled: &enabled})
		return err
	}, ErrCrawlerConfig},
	{"CrawlRefreshHistory", func(c *Client, id string) error { _, err := c.CrawlRefreshHistory(id, 10); return err }, ErrCrawlerConfig},
	{"CrawlArtifact", func(c *Client, id string) error { _, err := c.CrawlArtifact(id, ArtifactTypeWARC); return err }, ErrCrawlerConfig},

	{"GetSchedule", func(c *Client, id string) error { _, err := c.GetSchedule(id); return err }, ErrInvalidID},
	{"UpdateSchedule", func(c *Client, id string) error {
		_, err := c.UpdateSchedule(id, &UpdateScheduleRequest{})
		return err
	}, ErrInvalidID},
	{"CancelSchedule", func(c *Client, id string) error { return c.CancelSchedule(id) }, ErrInvalidID},
	{"PauseSchedule", func(c *Client, id string) error { _, err := c.PauseSchedule(id); return err }, ErrInvalidID},
	{"ResumeSchedule", func(c *Client, id string) error { _, err := c.ResumeSchedule(id); return err }, ErrInvalidID},
	{"ExecuteSchedule", func(c *Client, id string) error { _, err := c.ExecuteSchedule(id); return err }, ErrInvalidID},
}

func TestAnEmptyOrDotSegmentIDIsRefusedBeforeAnyRequest(t *testing.T) {
	ids := []struct {
		name string
		id   string
	}{{"an empty id", ""}, {"a dot", "."}, {"two dots", ".."}}
	for _, row := range callsOfAnID {
		for _, id := range ids {
			t.Run(row.name+" with "+id.name, func(t *testing.T) {
				client, api := newCloudBrowserAPI(t, http.StatusOK, `{}`)
				want := ErrInvalidID
				if id.id == "" {
					want = row.emptyIs
				}

				err := row.call(client, id.id)

				if err == nil {
					t.Fatalf("no error for the id %q", id.id)
				}
				if want == nil && errors.Is(err, ErrInvalidID) {
					t.Errorf("error %v, want the call's own error, not %v", err, ErrInvalidID)
				}
				if want != nil && !errors.Is(err, want) {
					t.Errorf("error %v, want %v", err, want)
				}
				if seen := api.requests(); len(seen) != 0 {
					t.Errorf("requests %q, want none", seen)
				}
			})
		}
	}
}

// TestNoCodeButIDSegmentCallsURLPathEscape reads the package's sources: url.PathEscape has one call, idSegment's in
// client.go.
func TestNoCodeButIDSegmentCallsURLPathEscape(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		source, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for number, line := range strings.Split(string(source), "\n") {
			if strings.Contains(line, "url.PathEscape(") {
				found = append(found, fmt.Sprintf("%s:%d", file, number+1))
			}
		}
	}

	if len(found) != 1 || !strings.HasPrefix(found[0], "client.go:") {
		t.Errorf("url.PathEscape at %q, want it only in idSegment of client.go", found)
	}
}
