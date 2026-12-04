package lessons_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/hadden-me/learnoo/internal/lessons"
	"github.com/hadden-me/learnoo/internal/rendering"
)

func TestSubmitRejectsIncompleteDraftsWhileDraftSavesSucceed(t *testing.T) {
	f := newFixture(t)

	incomplete, err := json.Marshal(map[string]any{
		"schemaVersion": 1,
		"title":         "Simulated incomplete draft",
		"language":      "fr",
		"status":        "unreviewed",
		"objective":     "",
		"blocks": []any{
			map[string]any{"type": "exercise", "title": "No solution", "children": []any{
				map[string]any{"type": "paragraph", "children": []any{
					map[string]any{"type": "math", "text": `\frac{1}{`},
				}},
			}},
			map[string]any{"type": "image", "src": "/static/complex-plane.svg", "alt": "IMG_1234.jpg"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Saving an incomplete draft must never be blocked.
	rev, err := f.store.CreateLesson(f.ctx, f.author, lessons.NewLesson{
		SubjectID: f.subject, Language: "fr", Fields: lessons.Fields{Content: incomplete},
	})
	if err != nil {
		t.Fatalf("CreateLesson incomplete draft: %v", err)
	}
	rev, err = f.store.SaveDraft(f.ctx, f.author, rev.ID, rev.Version, lessons.Fields{Content: incomplete})
	if err != nil {
		t.Fatalf("SaveDraft incomplete draft: %v", err)
	}

	// Submission must reject with IncompleteError and leave the draft untouched.
	before := f.snapshot(rev.ID)
	_, err = f.store.Submit(f.ctx, f.author, rev.ID, rev.Version)
	var inc *lessons.IncompleteError
	if !errors.As(err, &inc) {
		t.Fatalf("Submit incomplete draft: got %v, want *lessons.IncompleteError", err)
	}
	want := []struct{ path, code string }{
		{"objective", rendering.CheckObjectiveEmpty},
		{"blocks[0]", rendering.CheckExerciseMissingSolution},
		{"blocks[0].children[0].children[0]", rendering.CheckMathInvalid},
		{"blocks[1]", rendering.CheckImageAltFilename},
	}
	if len(inc.Checks) != len(want) {
		t.Fatalf("got %d checks (%+v), want %d", len(inc.Checks), inc.Checks, len(want))
	}
	for i, w := range want {
		if inc.Checks[i].BlockPath != w.path || inc.Checks[i].Code != w.code || inc.Checks[i].Message == "" {
			t.Errorf("check[%d] = %+v, want path=%q code=%q", i, inc.Checks[i], w.path, w.code)
		}
	}
	if after := f.snapshot(rev.ID); after != before {
		t.Fatalf("failed Submit changed draft state:\nbefore: %s\nafter:  %s", before, after)
	}
	var auditCount int
	if err := f.db.QueryRow(f.ctx, `SELECT count(*) FROM submission_audit WHERE revision_id = $1`, rev.ID).Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if auditCount != 0 {
		t.Fatalf("expected 0 submission_audit rows after rejected submit, got %d", auditCount)
	}

	// Fixing all issues and saving lets Submit succeed.
	rev, err = f.store.SaveDraft(f.ctx, f.author, rev.ID, rev.Version, lessons.Fields{Content: doc("Simulated complete draft", "fr")})
	if err != nil {
		t.Fatalf("SaveDraft fixed: %v", err)
	}
	submitted, err := f.store.Submit(f.ctx, f.author, rev.ID, rev.Version)
	if err != nil {
		t.Fatalf("Submit fixed draft: %v", err)
	}
	if submitted.Status != lessons.StatusInReview {
		t.Fatalf("status = %s, want in_review", submitted.Status)
	}
}
