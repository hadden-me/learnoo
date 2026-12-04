package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/hadden-me/learnoo/internal/rendering"
)

func TestSubmitEndpointEnforcesCompletenessChecks(t *testing.T) {
	f := newStudio(t)

	incomplete := map[string]any{
		"schemaVersion": 1,
		"title":         "TEST Brouillon incomplet",
		"language":      "fr",
		"status":        "unreviewed",
		"objective":     "",
		"blocks": []any{
			map[string]any{"type": "exercise", "title": "TEST Exercice", "children": []any{
				map[string]any{"type": "paragraph", "children": []any{
					map[string]any{"type": "math", "text": `\href{https://evil.test}{x}`},
				}},
			}},
			map[string]any{"type": "image", "src": "/static/complex-plane.svg", "alt": "complex-plane.svg"},
		},
	}

	// Creating and saving an incomplete draft succeed (201, 200).
	w := f.api(f.author, http.MethodPost, "/api/lessons", map[string]any{
		"subjectId": f.subject, "language": "fr", "content": incomplete,
	})
	wantStatus(t, "create incomplete draft", w, http.StatusCreated, "")
	rev := decodeRevision(t, w)

	w = f.api(f.author, http.MethodPut, revPath(rev.ID), map[string]any{
		"expectedVersion": rev.Version, "content": incomplete,
	})
	wantStatus(t, "save incomplete draft", w, http.StatusOK, "")
	rev = decodeRevision(t, w)

	// Direct HTTP submit (bypassing Studio) is rejected with 422 incomplete and structured checks.
	w = f.api(f.author, http.MethodPost, revPath(rev.ID)+"/submit", map[string]any{
		"expectedVersion": rev.Version,
	})
	wantStatus(t, "submit incomplete draft", w, http.StatusUnprocessableEntity, "incomplete")

	var body struct {
		Error struct {
			Code    string                      `json:"code"`
			Message string                      `json:"message"`
			Checks  []rendering.SubmissionCheck `json:"checks"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode error body: %v (%s)", err, w.Body)
	}
	want := []struct{ path, code string }{
		{"objective", rendering.CheckObjectiveEmpty},
		{"blocks[0]", rendering.CheckExerciseMissingSolution},
		{"blocks[0].children[0].children[0]", rendering.CheckMathUntrusted},
		{"blocks[1]", rendering.CheckImageAltFilename},
	}
	if len(body.Error.Checks) != len(want) {
		t.Fatalf("got %d checks (%+v), want %d", len(body.Error.Checks), body.Error.Checks, len(want))
	}
	for i, expected := range want {
		c := body.Error.Checks[i]
		if c.BlockPath != expected.path || c.Code != expected.code || c.Message == "" {
			t.Errorf("check[%d] = %+v, want blockPath=%q code=%q with message", i, c, expected.path, expected.code)
		}
	}

	// Revision stays in draft at the same version.
	w = f.api(f.author, http.MethodGet, revPath(rev.ID), nil)
	wantStatus(t, "get after refused submit", w, http.StatusOK, "")
	after := decodeRevision(t, w)
	if after.Status != "draft" || after.Version != rev.Version {
		t.Fatalf("draft changed after refused submit: status=%s version=%d (want draft, %d)", after.Status, after.Version, rev.Version)
	}

	// Fixing the draft and saving lets submission succeed.
	w = f.api(f.author, http.MethodPut, revPath(rev.ID), map[string]any{
		"expectedVersion": rev.Version, "content": testDoc("TEST Brouillon complet", "fr"),
	})
	wantStatus(t, "save complete draft", w, http.StatusOK, "")
	rev = decodeRevision(t, w)

	w = f.api(f.author, http.MethodPost, revPath(rev.ID)+"/submit", map[string]any{
		"expectedVersion": rev.Version,
	})
	wantStatus(t, "submit complete draft", w, http.StatusOK, "")
	submitted := decodeRevision(t, w)
	if submitted.Status != "in_review" {
		t.Fatalf("status = %s, want in_review", submitted.Status)
	}
}
