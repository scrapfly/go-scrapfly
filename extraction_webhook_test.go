package scrapfly

import (
	"reflect"
	"testing"
)

func webhookExtraction(client *Client) (*ExtractionResult, error) {
	return client.Extract(&ExtractionConfig{Body: []byte("<h1>Box of Chocolate Candy</h1>"), ContentType: "text/html", ExtractionPrompt: "the product name", Webhook: "my-webhook"})
}

// TestExtractAnswer reads each answer of the API to an extraction: its result, or an error when want is nil.
func TestExtractAnswer(t *testing.T) {
	for name, row := range map[string]struct {
		status int
		body   string
		want   *ExtractionResult
	}{
		"queued":        {201, `{"success":true,"job_uuid":"job-1","webhook_name":"my-webhook","webhook_queue_limit":10000}`, &ExtractionResult{JobUUID: "job-1"}},
		"extracted":     {200, `{"data":{"name":"candy"},"content_type":"application/json"}`, &ExtractionResult{Data: map[string]interface{}{"name": "candy"}, ContentType: "application/json"}},
		"201 no job":    {201, `{"success":true}`, nil},
		"201 empty job": {201, `{"success":true,"job_uuid":""}`, nil},
		"201 not json":  {201, `not json`, nil},
		"202 with job":  {202, `{"success":true,"job_uuid":"job-1"}`, nil},
	} {
		t.Run(name, func(t *testing.T) {
			client := screenshotAPI(t, row.status, "application/json", row.body)

			result, err := webhookExtraction(client)

			if (err != nil) != (row.want == nil) {
				t.Fatalf("error = %v, want result %+v", err, row.want)
			}
			if !reflect.DeepEqual(result, row.want) {
				t.Fatalf("result = %+v, want %+v", result, row.want)
			}
		})
	}
}
