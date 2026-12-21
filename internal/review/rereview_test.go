package review_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/hadden-me/learnoo/internal/catalogue"
	"github.com/hadden-me/learnoo/internal/curriculum"
	"github.com/hadden-me/learnoo/internal/permissions"
	"github.com/hadden-me/learnoo/internal/review"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func setDecisionTimeForTest(t *testing.T, db *pgxpool.Pool, revisionID int64, when time.Time) {
	t.Helper()
	ctx := context.Background()
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `ALTER TABLE review_decisions DISABLE TRIGGER zz_guard_review_decisions_append_only`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE review_decisions SET decided_at = $2 WHERE revision_id = $1`, revisionID, when.UTC()); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `ALTER TABLE review_decisions ENABLE TRIGGER zz_guard_review_decisions_append_only`)
		return err
	})
	if err != nil {
		t.Fatalf("set review decision time: %v", err)
	}
}

func TestNormalizeDueForReviewOptions(t *testing.T) {
	got, err := review.NormalizeDueForReviewOptions(review.DueForReviewOptions{})
	if err != nil || got.MaxAge != review.DefaultReReviewAge || got.DisableAgeCheck {
		t.Fatalf("defaults: got %+v, err=%v", got, err)
	}
	got, err = review.NormalizeDueForReviewOptions(review.DueForReviewOptions{
		MaxAge:          30 * 24 * time.Hour,
		DisableAgeCheck: true,
		SubjectCode:     "test-math",
	})
	if err != nil || !got.DisableAgeCheck || got.MaxAge != 0 || got.SubjectCode != "test-math" {
		t.Fatalf("disable age check: got %+v, err=%v", got, err)
	}
	for name, opts := range map[string]review.DueForReviewOptions{
		"negative age":     {MaxAge: -time.Second},
		"negative with off": {MaxAge: -time.Second, DisableAgeCheck: true},
		"too large age":    {MaxAge: (review.MaxReReviewAgeDays + 1) * 24 * time.Hour},
		"invalid subject":  {SubjectCode: "BAD_CODE"},
	} {
		if _, err := review.NormalizeDueForReviewOptions(opts); !errors.Is(err, review.ErrInvalidFilter) {
			t.Errorf("%s: got %v, want ErrInvalidFilter", name, err)
		}
	}
}

func TestDueForReviewAuthorization(t *testing.T) {
	w := newWithdrawEnv(t)
	first := w.approved(w.submitted(w.author, w.subject, "Published lesson"))
	w.published(first)
	setDecisionTimeForTest(t, w.db, first.ID, time.Now().Add(-400*24*time.Hour))

	student := w.user("student")
	disabledAdmin := w.user("disabled-admin", permissions.Administrator)
	if err := w.exec(`UPDATE users SET disabled_at = now() WHERE id = $1`, disabledAdmin); err != nil {
		t.Fatal(err)
	}

	for name, actor := range map[string]permissions.Actor{
		"zero user":      permissions.UserActor(0),
		"student":        permissions.UserActor(student),
		"author":         permissions.UserActor(w.author),
		"reviewer":       permissions.UserActor(w.reviewer),
		"publisher":      permissions.UserActor(w.publisher),
		"disabled admin": permissions.UserActor(disabledAdmin),
	} {
		if _, err := w.review.DueForReview(w.ctx, actor, review.DueForReviewOptions{}); !errors.Is(err, review.ErrDenied) {
			t.Errorf("%s: got %v, want ErrDenied", name, err)
		}
	}

	// Active administrator and local operator both succeed.
	for name, actor := range map[string]permissions.Actor{
		"admin":    permissions.UserActor(w.admin),
		"operator": testOperator,
	} {
		items, err := w.review.DueForReview(w.ctx, actor, review.DueForReviewOptions{})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(items) != 1 || items[0].LessonID != first.LessonID || !items[0].DueByAge {
			t.Fatalf("%s: unexpected items %+v", name, items)
		}
	}
}

func TestDueForReviewAgeRestoreAndExclusions(t *testing.T) {
	w := newWithdrawEnv(t)
	rev1, rev2 := w.firstAndSecond()

	oldTime := time.Date(2024, time.March, 10, 12, 0, 0, 0, time.UTC)
	recentTime := time.Now().UTC().Add(-2 * 24 * time.Hour)
	setDecisionTimeForTest(t, w.db, rev1.ID, oldTime)
	setDecisionTimeForTest(t, w.db, rev2.ID, recentTime)

	// Unpublished approved revision is excluded.
	unpub := w.approved(w.submitted(w.author, w.subject, "Unpublished lesson"))
	setDecisionTimeForTest(t, w.db, unpub.ID, oldTime)

	// Archived published lesson is excluded.
	archived := w.approved(w.submitted(w.author, w.subject, "Archived lesson"))
	w.published(archived)
	setDecisionTimeForTest(t, w.db, archived.ID, oldTime)
	if err := w.exec(`UPDATE lessons SET archived_at = now() WHERE id = $1`, archived.LessonID); err != nil {
		t.Fatal(err)
	}

	// Currently published rev2 is recent -> nothing due under default 365 days.
	items, err := w.review.DueForReview(w.ctx, permissions.UserActor(w.admin), review.DueForReviewOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Fatalf("expected 0 due lessons while rev2 is published, got %+v", items)
	}

	// Restoring older rev1 (LRN-009) brings the lesson into the due list with rev1's approval date.
	if _, err := w.review.Restore(w.ctx, w.admin, rev1.ID, ptr(rev2.ID)); err != nil {
		t.Fatal(err)
	}
	items, err = w.review.DueForReview(w.ctx, permissions.UserActor(w.admin), review.DueForReviewOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("expected 1 due lesson after restoring rev1, got %+v", items)
	}
	got := items[0]
	if got.LessonID != rev1.LessonID || got.RevisionID != rev1.ID || got.RevisionNumber != 1 {
		t.Errorf("unexpected revision identity: %+v", got)
	}
	if !got.ApprovedAt.Equal(oldTime) || !got.DueByAge || got.DueByCurriculum {
		t.Errorf("unexpected due metadata: %+v", got)
	}

	// Unpublishing removes it from the due list.
	if _, err := w.review.Unpublish(w.ctx, w.admin, rev1.LessonID, "TEST unpublish", rev1.ID); err != nil {
		t.Fatal(err)
	}
	items, err = w.review.DueForReview(w.ctx, permissions.UserActor(w.admin), review.DueForReviewOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Fatalf("expected 0 due lessons after unpublish, got %+v", items)
	}
}

func TestDueForReviewCurriculumChanges(t *testing.T) {
	w := newWithdrawEnv(t)
	otherSubject := w.newSubject("simulated-physics")
	otherReviewer := w.env.reviewer("other-reviewer", []int64{otherSubject})

	mathRev := w.approved(w.submitted(w.author, w.subject, "Math lesson"))
	setDecisionTimeForTest(t, w.db, mathRev.ID, time.Now().UTC().Add(-time.Minute))
	w.published(mathRev)

	otherSub := w.submitted(w.author, otherSubject, "Physics lesson")
	otherRev, err := w.review.Approve(w.ctx, otherReviewer, otherSub.ID, "", review.CompleteChecklist())
	if err != nil {
		t.Fatal(err)
	}
	setDecisionTimeForTest(t, w.db, otherRev.ID, time.Now().UTC().Add(-time.Minute))
	w.published(otherRev)

	// Display-only rename and reorder (migrations/0012) must NOT mark lessons due.
	cat := catalogue.NewStore(w.db)
	frName := "TEST Mathématiques"
	if _, _, err := cat.SetSubjectNames(w.ctx, permissions.UserActor(w.admin), "simulated-math", &frName, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := cat.SetSubjectOrder(w.ctx, permissions.UserActor(w.admin), "simulated-math", 5); err != nil {
		t.Fatal(err)
	}

	// In-progress draft curriculum edition must NOT mark lessons due.
	cur := curriculum.NewStore(w.db)
	lv, err := cur.CreateLevel(w.ctx, permissions.UserActor(w.admin), curriculum.Entry{
		Code: "test-bac", NameFR: "TEST Bac", NameAR: "TEST بكالوريا",
	})
	if err != nil {
		t.Fatal(err)
	}
	sec, err := cur.CreateSection(w.ctx, permissions.UserActor(w.admin), lv.ID, curriculum.Entry{
		Code: "test-sec", NameFR: "TEST Maths", NameAR: "TEST رياضيات",
	})
	if err != nil {
		t.Fatal(err)
	}
	ed, err := cur.CreateEdition(w.ctx, permissions.UserActor(w.admin), sec.ID, curriculum.NewEdition{
		Code: "test-2026", LabelFR: "TEST 2026", LabelAR: "TEST 2026",
	})
	if err != nil {
		t.Fatal(err)
	}
	ed, _, err = cur.AddAssignment(w.ctx, permissions.UserActor(w.admin), ed.ID, ed.Version, w.subject)
	if err != nil {
		t.Fatal(err)
	}

	items, err := w.review.DueForReview(w.ctx, permissions.UserActor(w.admin), review.DueForReviewOptions{DisableAgeCheck: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Fatalf("draft edition or display rename should not trigger due-for-review, got %+v", items)
	}

	// Making the edition current records an effective curriculum change for simulated-math only.
	if _, _, err := cur.MakeCurrent(w.ctx, permissions.UserActor(w.admin), ed.ID, ed.Version, nil); err != nil {
		t.Fatal(err)
	}
	items, err = w.review.DueForReview(w.ctx, permissions.UserActor(w.admin), review.DueForReviewOptions{DisableAgeCheck: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].LessonID != mathRev.LessonID || items[0].DueByAge || !items[0].DueByCurriculum || items[0].CurriculumChangedAt == nil {
		t.Fatalf("expected only math lesson due by curriculum, got %+v", items)
	}

	// Filtering by another subject excludes it.
	items, err = w.review.DueForReview(w.ctx, permissions.UserActor(w.admin), review.DueForReviewOptions{
		DisableAgeCheck: true,
		SubjectCode:     "simulated-physics",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Fatalf("expected 0 due physics lessons, got %+v", items)
	}

	// Publishing a new revision approved AFTER the curriculum change clears the due state.
	mathRev2 := w.approved(w.successor(w.author, mathRev.LessonID, "Math lesson v2"))
	w.published(mathRev2)
	items, err = w.review.DueForReview(w.ctx, permissions.UserActor(w.admin), review.DueForReviewOptions{DisableAgeCheck: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Fatalf("expected 0 due lessons after re-reviewing past curriculum change, got %+v", items)
	}

	// Adding an official chapter to simulated-physics marks the older physics lesson due.
	if _, _, _, err := cat.AddChapter(w.ctx, testOperator, "simulated-physics", "test-ch-new"); err != nil {
		t.Fatal(err)
	}
	items, err = w.review.DueForReview(w.ctx, permissions.UserActor(w.admin), review.DueForReviewOptions{
		DisableAgeCheck: true,
		SubjectCode:     "simulated-physics",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].LessonID != otherRev.LessonID || !items[0].DueByCurriculum {
		t.Fatalf("expected physics lesson due after add-chapter, got %+v", items)
	}
}
