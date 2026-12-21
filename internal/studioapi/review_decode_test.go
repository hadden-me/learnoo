package studioapi

import (
	"encoding/json"
	"testing"
)

// Review and publication request types (review.go), checked by
// TestRequestTypesAreSupported.
func init() {
	checkedRequestTypes = append(checkedRequestTypes,
		requestType{&decisionRequest{}, decisionKeys},
		requestType{&struct{}{}, nil}, // publish
	)
}

func TestDecodeChecklistJSON(t *testing.T) {
	if cl, err := decodeChecklistJSON(nil); err != nil || cl != nil {
		t.Fatalf("nil raw: cl=%+v err=%v", cl, err)
	}
	cl, err := decodeChecklistJSON(json.RawMessage(`{"version":1,"items":{"mathematical_accuracy":"confirmed"}}`))
	if err != nil || cl == nil || cl.Version != 1 || cl.Items["mathematical_accuracy"] != "confirmed" {
		t.Fatalf("valid checklist: cl=%+v err=%v", cl, err)
	}
	for name, raw := range map[string]string{
		"null":          `null`,
		"array":         `[]`,
		"missing ver":   `{"items":{}}`,
		"missing items": `{"version":1}`,
		"float version": `{"version":1.0,"items":{}}`,
		"str version":   `{"version":"1","items":{}}`,
		"null items":    `{"version":1,"items":null}`,
		"null value":    `{"version":1,"items":{"mathematical_accuracy":null}}`,
		"bool value":    `{"version":1,"items":{"mathematical_accuracy":true}}`,
		"unknown key":   `{"version":1,"items":{},"extra":1}`,
		"dup key":       `{"version":1,"version":1,"items":{}}`,
		"dup item key":  `{"version":1,"items":{"a":"confirmed","a":"failed"}}`,
	} {
		if got, err := decodeChecklistJSON(json.RawMessage(raw)); err == nil {
			t.Errorf("%s: expected error, got %+v", name, got)
		}
	}
}
