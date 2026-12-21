package review_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/hadden-me/learnoo/internal/lessons"
	"github.com/hadden-me/learnoo/internal/review"
)

func TestValidateChecklistUnit(t *testing.T) {
	items := review.ChecklistItems(review.ActiveChecklistVersion)
	if len(items) != 5 {
		t.Fatalf("active v1 checklist items: %v", items)
	}
	if review.ChecklistItems(99) != nil {
		t.Fatal("unknown version should return nil")
	}

	// Complete v1 approval succeeds.
	v, raw, err := review.ValidateChecklist(review.ActionApprove, review.CompleteChecklist())
	if err != nil || v != 1 || len(raw) == 0 {
		t.Fatalf("complete approve: v=%d raw=%s err=%v", v, raw, err)
	}

	// Approval without checklist or with missing/failed items fails with ErrChecklistIncomplete.
	for name, cl := range map[string]*review.Checklist{
		"nil":   nil,
		"empty": review.EmptyChecklist(),
		"missing one": {Version: 1, Items: map[string]string{
			review.ChecklistMathematicalAccuracy:  review.ChecklistConfirmed,
			review.ChecklistCurriculumAlignment:   review.ChecklistConfirmed,
			review.ChecklistLanguageClarity:       review.ChecklistConfirmed,
			review.ChecklistExercisesAndSolutions: review.ChecklistConfirmed,
		}},
		"one failed": {Version: 1, Items: map[string]string{
			review.ChecklistMathematicalAccuracy:  review.ChecklistConfirmed,
			review.ChecklistCurriculumAlignment:   review.ChecklistConfirmed,
			review.ChecklistLanguageClarity:       review.ChecklistConfirmed,
			review.ChecklistExercisesAndSolutions: review.ChecklistFailed,
			review.ChecklistMediaRights:           review.ChecklistConfirmed,
		}},
	} {
		if _, _, err := review.ValidateChecklist(review.ActionApprove, cl); !errors.Is(err, review.ErrChecklistIncomplete) {
			t.Errorf("approve %s: got %v, want ErrChecklistIncomplete", name, err)
		}
	}

	// Invalid version, unknown item or unknown status fails with ErrInvalidChecklist on both actions.
	for name, cl := range map[string]*review.Checklist{
		"version 0":      {Version: 0, Items: map[string]string{}},
		"version 2":      {Version: 2, Items: map[string]string{}},
		"unknown item":   {Version: 1, Items: map[string]string{"made_up": review.ChecklistConfirmed}},
		"invalid status": {Version: 1, Items: map[string]string{review.ChecklistMediaRights: "unknown"}},
	} {
		for _, act := range []string{review.ActionApprove, review.ActionRequestChanges} {
			if _, _, err := review.ValidateChecklist(act, cl); !errors.Is(err, review.ErrInvalidChecklist) {
				t.Errorf("%s %s: got %v, want ErrInvalidChecklist", act, name, err)
			}
		}
	}

	// Request changes accepts nil (defaults to active version with {}), empty, failed, and mixed items.
	v, raw, err = review.ValidateChecklist(review.ActionRequestChanges, nil)
	if err != nil || v != 1 || string(raw) != "{}" {
		t.Fatalf("request_changes nil: v=%d raw=%s err=%v", v, raw, err)
	}
	v, raw, err = review.ValidateChecklist(review.ActionRequestChanges, &review.Checklist{
		Version: 1,
		Items: map[string]string{
			review.ChecklistMathematicalAccuracy: review.ChecklistFailed,
			review.ChecklistMediaRights:          review.ChecklistConfirmed,
		},
	})
	if err != nil || v != 1 || len(raw) == 0 {
		t.Fatalf("request_changes mixed: v=%d raw=%s err=%v", v, raw, err)
	}
}

func TestChecklistStoreAndDatabaseGuards(t *testing.T) {
	e := newEnv(t)
	reviewer := e.reviewer("reviewer", []int64{e.subject})
	rev := e.submitted(e.author, e.subject, "Checklist guarded")
	before := e.state(rev)

	// Store rejects incomplete/invalid approvals without changing state.
	if _, err := e.review.Approve(e.ctx, reviewer, rev.ID, "", nil); !errors.Is(err, review.ErrChecklistIncomplete) {
		t.Fatalf("approve nil checklist: %v", err)
	}
	if _, err := e.review.Approve(e.ctx, reviewer, rev.ID, "", review.FailedChecklist(review.ChecklistMediaRights)); !errors.Is(err, review.ErrChecklistIncomplete) {
		t.Fatalf("approve failed checklist: %v", err)
	}
	if _, err := e.review.Approve(e.ctx, reviewer, rev.ID, "", &review.Checklist{Version: 2, Items: map[string]string{}}); !errors.Is(err, review.ErrInvalidChecklist) {
		t.Fatalf("approve wrong version: %v", err)
	}

	// Direct SQL guard rejects missing, wrong-version, unknown-item, invalid-answer and unconfirmed approvals.
	wantGuard(t, "direct SQL missing checklist", e.inTx(
		fmt.Sprintf(`INSERT INTO review_decisions (revision_id, reviewer_id, action) VALUES (%d, %d, 'approve')`, rev.ID, reviewer),
		statusSQL(rev.ID, "approved")), "requires checklist")
	wantGuard(t, "direct SQL wrong version", e.inTx(
		fmt.Sprintf(`INSERT INTO review_decisions (revision_id, reviewer_id, action, checklist_version, checklist_answers) VALUES (%d, %d, 'approve', 2, %s)`, rev.ID, reviewer, completeChecklistSQL),
		statusSQL(rev.ID, "approved")), "not the active checklist version")
	wantGuard(t, "direct SQL unknown item", e.inTx(
		fmt.Sprintf(`INSERT INTO review_decisions (revision_id, reviewer_id, action, comment, checklist_version, checklist_answers) VALUES (%d, %d, 'request_changes', 'Fix.', 1, '{"unknown_item":"failed"}'::jsonb)`, rev.ID, reviewer),
		statusSQL(rev.ID, "changes_requested")), "unknown checklist item")
	wantGuard(t, "direct SQL invalid answer", e.inTx(
		fmt.Sprintf(`INSERT INTO review_decisions (revision_id, reviewer_id, action, comment, checklist_version, checklist_answers) VALUES (%d, %d, 'request_changes', 'Fix.', 1, '{"mathematical_accuracy":true}'::jsonb)`, rev.ID, reviewer),
		statusSQL(rev.ID, "changes_requested")), "invalid checklist answer")
	wantGuard(t, "direct SQL unconfirmed approval", e.inTx(
		fmt.Sprintf(`INSERT INTO review_decisions (revision_id, reviewer_id, action, checklist_version, checklist_answers) VALUES (%d, %d, 'approve', 1, '{"mathematical_accuracy":"confirmed"}'::jsonb)`, rev.ID, reviewer),
		statusSQL(rev.ID, "approved")), "approval requires checklist item")
	if after := e.state(rev); after != before {
		t.Fatalf("rejected checklist writes changed state: %s -> %s", before, after)
	}

	// Change request stores failed items and version 1; revision reload preserves them.
	req, err := e.review.RequestChanges(e.ctx, reviewer, rev.ID, "Fix formula and exercise.", &review.Checklist{
		Version: 1,
		Items: map[string]string{
			review.ChecklistMathematicalAccuracy:  review.ChecklistFailed,
			review.ChecklistExercisesAndSolutions: review.ChecklistFailed,
			review.ChecklistCurriculumAlignment:   review.ChecklistConfirmed,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if req.Status != lessons.StatusChangesRequested || req.Decision == nil || req.Decision.Checklist == nil ||
		req.Decision.Checklist.Version != 1 || len(req.Decision.Checklist.Items) != 3 ||
		req.Decision.Checklist.Items[review.ChecklistMathematicalAccuracy] != review.ChecklistFailed ||
		req.Decision.Checklist.Items[review.ChecklistExercisesAndSolutions] != review.ChecklistFailed ||
		req.Decision.Checklist.Items[review.ChecklistCurriculumAlignment] != review.ChecklistConfirmed {
		t.Fatalf("unexpected request_changes checklist: %+v", req.Decision)
	}
	reloaded, err := e.lessons.Revision(e.ctx, rev.ID)
	if err != nil || reloaded.Decision == nil || reloaded.Decision.Checklist == nil ||
		reloaded.Decision.Checklist.Version != 1 || reloaded.Decision.Checklist.Items[review.ChecklistMathematicalAccuracy] != review.ChecklistFailed {
		t.Fatalf("reloaded decision lost checklist: %+v %v", reloaded.Decision, err)
	}
}
