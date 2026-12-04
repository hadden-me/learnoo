package rendering

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSubmissionCompletenessContractCases verifies parity between Go and Studio
// (web/studio/test/completeness.test.ts) on the shared contract cases. Every
// case must remain a valid schema v1 draft (Decode succeeds) so drafts stay
// saveable even when submission checks fail.
func TestSubmissionCompletenessContractCases(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "web", "studio", "test", "contract", "completeness.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name     string `json:"name"`
		Source   string `json:"source"`
		Expected []struct {
			BlockPath string `json:"blockPath"`
			Code      string `json:"code"`
		} `json:"expected"`
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("no completeness contract cases")
	}
	for _, c := range cases {
		doc, err := Decode(strings.NewReader(c.Source))
		if err != nil {
			t.Errorf("%s: draft should remain schema-valid, got Decode error: %v", c.Name, err)
			continue
		}
		got := CheckSubmissionCompleteness(doc)
		if len(got) != len(c.Expected) {
			t.Errorf("%s: got %d checks (%+v), want %d (%+v)", c.Name, len(got), got, len(c.Expected), c.Expected)
			continue
		}
		for i, want := range c.Expected {
			if got[i].BlockPath != want.BlockPath || got[i].Code != want.Code || got[i].Message == "" {
				t.Errorf("%s[%d]: got %+v, want blockPath=%q code=%q with non-empty message",
					c.Name, i, got[i], want.BlockPath, want.Code)
			}
		}
	}
}

func TestSubmissionCompletenessRepresentativeFixtures(t *testing.T) {
	// Representative complete fixtures and Studio golden export must have zero
	// false positives.
	for _, path := range []string{
		filepath.Join("fixtures", "complex-numbers.json"),
		filepath.Join("fixtures", "bidi.json"),
		filepath.Join("..", "..", "web", "studio", "test", "golden", "studio-features.json"),
	} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("%s: decode: %v", path, err)
		}
		if checks := CheckSubmissionCompleteness(doc); len(checks) != 0 {
			t.Errorf("%s: unexpected completeness failures: %+v", path, checks)
		}
	}

	// failure.json intentionally holds a malformed formula (\frac{1}{).
	data, err := os.ReadFile(filepath.Join("fixtures", "failure.json"))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("failure.json: decode: %v", err)
	}
	checks := CheckSubmissionCompleteness(doc)
	foundMathInvalid := false
	for _, ch := range checks {
		if ch.Code == CheckMathInvalid {
			foundMathInvalid = true
		}
	}
	if !foundMathInvalid {
		t.Errorf("failure.json: expected math_invalid check, got %+v", checks)
	}
}
