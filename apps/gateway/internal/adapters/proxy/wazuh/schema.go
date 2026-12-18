package wazuh

import "encoding/json"

type searchRequest struct {
	PIT            *pointInTime     `json:"pit,omitempty"`
	Size           int              `json:"size"`
	TrackTotalHits bool             `json:"track_total_hits"`
	Timeout        string           `json:"timeout,omitempty"`
	Query          map[string]any   `json:"query"`
	Sort           []map[string]any `json:"sort,omitempty"`
	SearchAfter    []any            `json:"search_after,omitempty"`
	Source         *sourceFilter    `json:"_source,omitempty"`
	Aggregations   map[string]any   `json:"aggs,omitempty"`
}

type sourceFilter struct {
	Includes []string `json:"includes"`
}

type searchResponse struct {
	TimedOut bool `json:"timed_out"`
	Shards   struct {
		Failed int `json:"failed"`
	} `json:"_shards"`
	Hits struct {
		Total hitsTotal   `json:"total"`
		Hits  []searchHit `json:"hits"`
	} `json:"hits"`
	Aggregations map[string]json.RawMessage `json:"aggregations"`
}

type hitsTotal struct {
	Value    int64  `json:"value"`
	Relation string `json:"relation"`
}

type searchHit struct {
	Index  string          `json:"_index"`
	ID     string          `json:"_id"`
	Sort   []any           `json:"sort,omitempty"`
	Source json.RawMessage `json:"_source"`
}

type compositeAggregation struct {
	Buckets []struct {
		Key      map[string]any `json:"key"`
		DocCount int64          `json:"doc_count"`
	} `json:"buckets"`
	AfterKey map[string]any `json:"after_key"`
}
