package scrapfly

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
)

// CrawlerExtractionRule is the extraction rule of the pages whose path matches a pattern.
type CrawlerExtractionRule struct {
	// Pattern is matched on the path of a page, e.g. "/products/*".
	Pattern string
	// Rule is the value of the pattern, e.g. map[string]string{"type": "model", "value": "product"}.
	Rule interface{}
}

// CrawlerExtractionRules is a list of extraction rules. In JSON it is one object, whose
// patterns keep the order of the list.
type CrawlerExtractionRules []CrawlerExtractionRule

// MarshalJSON writes the rules as an object, in the order of the list.
func (r CrawlerExtractionRules) MarshalJSON() ([]byte, error) {
	if r == nil {
		return []byte("null"), nil
	}

	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, rule := range r {
		if i > 0 {
			buf.WriteByte(',')
		}
		pattern, err := json.Marshal(rule.Pattern)
		if err != nil {
			return nil, err
		}
		value, err := json.Marshal(rule.Rule)
		if err != nil {
			return nil, fmt.Errorf("extraction rule %q: %w", rule.Pattern, err)
		}
		buf.Write(pattern)
		buf.WriteByte(':')
		buf.Write(value)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// validatePatterns returns an error when two rules have the same pattern.
func (r CrawlerExtractionRules) validatePatterns() error {
	seen := make(map[string]struct{}, len(r))
	for _, rule := range r {
		if _, found := seen[rule.Pattern]; found {
			return fmt.Errorf("%w: OrderedExtractionRules has two rules for the pattern %q", ErrCrawlerConfig, rule.Pattern)
		}
		seen[rule.Pattern] = struct{}{}
	}
	return nil
}

// UnmarshalJSON reads the rules of an object, in the order they are written. A pattern
// written twice keeps its first place and its last rule.
func (r *CrawlerExtractionRules) UnmarshalJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	open, err := dec.Token()
	if err != nil {
		return err
	}
	if open == nil {
		*r = nil
		return nil
	}
	if open != json.Delim('{') {
		return errors.New("extraction rules must be a JSON object")
	}

	rules := CrawlerExtractionRules{}
	places := map[string]int{}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return err
		}
		var rule interface{}
		if err := dec.Decode(&rule); err != nil {
			return err
		}
		pattern := key.(string)
		if place, found := places[pattern]; found {
			rules[place].Rule = rule
			continue
		}
		places[pattern] = len(rules)
		rules = append(rules, CrawlerExtractionRule{Pattern: pattern, Rule: rule})
	}
	*r = rules
	return nil
}
