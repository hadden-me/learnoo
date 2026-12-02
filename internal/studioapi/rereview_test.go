package studioapi

import (
	"net/url"
	"testing"
	"time"

	"github.com/hadden-me/learnoo/internal/review"
)

func TestParseDueReviewQuery(t *testing.T) {
	valid := []struct {
		name     string
		raw      string
		wantDays int
		wantAge  time.Duration
		wantOff  bool
		wantSubj string
	}{
		{"defaults", "", review.DefaultReReviewAgeDays, review.DefaultReReviewAge, false, ""},
		{"custom age", "maxAgeDays=180", 180, 180 * 24 * time.Hour, false, ""},
		{"zero disables age check", "maxAgeDays=0", 0, 0, true, ""},
		{"max age bound", "maxAgeDays=36500", 36500, 36500 * 24 * time.Hour, false, ""},
		{"subject filter", "subject=test-math", review.DefaultReReviewAgeDays, review.DefaultReReviewAge, false, "test-math"},
		{"both filters", "maxAgeDays=90&subject=test-math", 90, 90 * 24 * time.Hour, false, "test-math"},
	}
	for _, tc := range valid {
		q, err := url.ParseQuery(tc.raw)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		opts, days, ok := parseDueReviewQuery(q)
		if !ok {
			t.Errorf("%s: rejected valid query %q", tc.name, tc.raw)
			continue
		}
		if days != tc.wantDays || opts.MaxAge != tc.wantAge || opts.DisableAgeCheck != tc.wantOff || opts.SubjectCode != tc.wantSubj {
			t.Errorf("%s: got (%+v, %d), want age=%v off=%v subj=%q days=%d",
				tc.name, opts, days, tc.wantAge, tc.wantOff, tc.wantSubj, tc.wantDays)
		}
	}

	invalid := []string{
		"unknown=1",
		"maxAgeDays=",
		"maxAgeDays=-1",
		"maxAgeDays=+10",
		"maxAgeDays=01",
		"maxAgeDays=36501",
		"maxAgeDays=abc",
		"maxAgeDays=10&maxAgeDays=20",
		"subject=",
		"subject=UPPER",
		"subject=-bad",
		"subject=a&subject=b",
	}
	for _, raw := range invalid {
		q, err := url.ParseQuery(raw)
		if err != nil {
			t.Fatalf("parse %q: %v", raw, err)
		}
		if _, _, ok := parseDueReviewQuery(q); ok {
			t.Errorf("accepted invalid query %q", raw)
		}
	}
}
