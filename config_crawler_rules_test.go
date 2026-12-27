package scrapfly

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

const (
	preciseFirstJSON = `{"/products/featured":{"type":"model","value":"product"},"/products/*":{"type":"prompt","value":"title"}}`
	generalFirstJSON = `{"/products/*":{"type":"prompt","value":"title"},"/products/featured":{"type":"model","value":"product"}}`
)

var (
	preciseRule = CrawlerExtractionRule{Pattern: "/products/featured", Rule: map[string]interface{}{"type": "model", "value": "product"}}
	generalRule = CrawlerExtractionRule{Pattern: "/products/*", Rule: map[string]interface{}{"type": "prompt", "value": "title"}}
)

// The body has the rules of the list in its order, those of the map sorted, for a seed URL and for a list of URLs.
func TestCrawlerConfig_ExtractionRulesBody(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		cfg        CrawlerConfig
	}{
		{"precise first", preciseFirstJSON, CrawlerConfig{OrderedExtractionRules: CrawlerExtractionRules{preciseRule, generalRule}}},
		{"general first", generalFirstJSON, CrawlerConfig{OrderedExtractionRules: CrawlerExtractionRules{generalRule, preciseRule}}},
		{"map", generalFirstJSON, CrawlerConfig{ExtractionRules: map[string]interface{}{preciseRule.Pattern: preciseRule.Rule, generalRule.Pattern: generalRule.Rule}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seedCfg, listCfg := tc.cfg, tc.cfg
			seedCfg.URL = "https://web-scraping.dev/"
			listCfg.URLList = []string{"https://web-scraping.dev/products"}

			seed, err := seedCfg.toJSONBody()
			if err != nil {
				t.Fatal(err)
			}
			list, _, err := listCfg.toMultipartBody()
			if err != nil {
				t.Fatal(err)
			}

			for source, body := range map[string][]byte{"seed": seed, "list": list} {
				if want := `"extraction_rules":` + tc.want; !strings.Contains(string(body), want) {
					t.Errorf("%s: body %s does not hold %s", source, body, want)
				}
			}
		})
	}
}

func TestCrawlerConfig_ExtractionRulesRefused(t *testing.T) {
	for _, tc := range []struct {
		name string
		cfg  CrawlerConfig
		want []string
	}{
		{"map and list", CrawlerConfig{ExtractionRules: map[string]interface{}{"*": generalRule.Rule}, OrderedExtractionRules: CrawlerExtractionRules{preciseRule}}, []string{"ExtractionRules and OrderedExtractionRules"}},
		{"pattern twice", CrawlerConfig{OrderedExtractionRules: CrawlerExtractionRules{preciseRule, generalRule, preciseRule}}, []string{"OrderedExtractionRules", preciseRule.Pattern}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seed, list := tc.cfg, tc.cfg
			seed.URL = "https://web-scraping.dev/"
			list.URLList = []string{"https://web-scraping.dev/products"}

			_, seedErr := seed.toJSONBody()
			_, _, listErr := list.toMultipartBody()

			for source, err := range map[string]error{"seed": seedErr, "list": listErr} {
				if !errors.Is(err, ErrCrawlerConfig) {
					t.Fatalf("%s: err = %v, want ErrCrawlerConfig", source, err)
				}
				for _, want := range tc.want {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("%s: err = %v, want it to name %s", source, err, want)
					}
				}
			}
		})
	}
}

func TestCrawlerExtractionRules_UnmarshalJSON(t *testing.T) {
	for _, tc := range []struct {
		name, data string
		want       CrawlerExtractionRules
	}{
		{"precise first", preciseFirstJSON, CrawlerExtractionRules{preciseRule, generalRule}},
		{"general first", generalFirstJSON, CrawlerExtractionRules{generalRule, preciseRule}},
		{"empty", `{}`, CrawlerExtractionRules{}},
		{"null", `null`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rules := CrawlerExtractionRules{{Pattern: "/old"}}

			if err := json.Unmarshal([]byte(tc.data), &rules); err != nil {
				t.Fatal(err)
			}

			if !reflect.DeepEqual(rules, tc.want) {
				t.Errorf("rules = %#v, want %#v", rules, tc.want)
			}
			if data, err := json.Marshal(rules); err != nil || string(data) != tc.data {
				t.Errorf("written back as %s, %v, want %s", data, err, tc.data)
			}
		})
	}
}

// A pattern written twice has its first place and its last rule.
func TestCrawlerExtractionRules_UnmarshalJSONPatternTwice(t *testing.T) {
	var rules CrawlerExtractionRules

	if err := json.Unmarshal([]byte(`{"/a":1,"/b":2,"/a":3}`), &rules); err != nil {
		t.Fatal(err)
	}

	want := CrawlerExtractionRules{{Pattern: "/a", Rule: 3.0}, {Pattern: "/b", Rule: 2.0}}
	if !reflect.DeepEqual(rules, want) {
		t.Errorf("rules = %#v, want %#v", rules, want)
	}
}

func TestCrawlerExtractionRules_UnmarshalJSONError(t *testing.T) {
	for _, data := range []string{`[]`, `"*"`, `1`, `{"*":`} {
		var rules CrawlerExtractionRules
		if err := json.Unmarshal([]byte(data), &rules); err == nil {
			t.Errorf("%s: rules = %#v, want an error", data, rules)
		}
	}
}

func TestCrawlerExtractionRules_MarshalJSONError(t *testing.T) {
	_, err := json.Marshal(CrawlerExtractionRules{{Pattern: "/products/*", Rule: make(chan int)}})

	if err == nil || !strings.Contains(err.Error(), "/products/*") {
		t.Errorf("err = %v, want one that names the pattern", err)
	}
}
