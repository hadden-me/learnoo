package server_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/hadden-me/learnoo/internal/i18n"
	"github.com/hadden-me/learnoo/internal/review"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func backdateReviewForTest(t *testing.T, db *pgxpool.Pool, revisionID int64, when time.Time) {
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
		t.Fatalf("backdate review decision %d: %v", revisionID, err)
	}
}

type dueReviewBody struct {
	MaxAgeDays int `json:"maxAgeDays"`
	Lessons    []struct {
		LessonID            int64   `json:"lessonId"`
		PublicID            string  `json:"publicId"`
		SubjectCode         string  `json:"subjectCode"`
		Language            string  `json:"language"`
		Title               string  `json:"title"`
		RevisionID          int64   `json:"revisionId"`
		RevisionNumber      int     `json:"revisionNumber"`
		ApprovedBy          int64   `json:"approvedBy"`
		ApproverName        string  `json:"approverName"`
		ApprovedAt          string  `json:"approvedAt"`
		DueByAge            bool    `json:"dueByAge"`
		DueByCurriculum     bool    `json:"dueByCurriculum"`
		CurriculumChangedAt *string `json:"curriculumChangedAt"`
	} `json:"lessons"`
}

func withLocaleCookie(l i18n.Locale) reqOpt {
	return func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: i18n.CookieName, Value: string(l)})
	}
}

func TestLessonReviewDateFollowsPublishedRevisionAndRestore(t *testing.T) {
	f := newReader(t)

	rev1 := f.approved(0, readerDoc("TEST Leçon v1", "fr"), "fr", nil)
	d1 := time.Date(2025, time.January, 15, 10, 0, 0, 0, time.UTC)
	backdateReviewForTest(t, f.db, rev1.ID, d1)
	p := f.publish(rev1)

	// French reader displays rev1's approval date next to author/reviewer credit.
	w := f.get(f.student, lessonPath(p.publicID))
	wantPage(t, "lesson rev1 fr", w, http.StatusOK,
		`Rédigé par <bdi class="author">TEST Autrice Amel</bdi>`,
		`Relu et approuvé par <bdi class="reviewer">TEST Relecteur Karim</bdi>`,
		`Relue le <time class="reviewed-date" datetime="2025-01-15">15 janvier 2025</time>`,
	)

	// Arabic interface renders the same date localized with Western digits.
	wAR := f.page(f.student, http.MethodGet, lessonPath(p.publicID), nil, withLocaleCookie(i18n.AR))
	checkReaderHeaders(t, "GET lesson ar", wAR)
	wantPage(t, "lesson rev1 ar", wAR, http.StatusOK,
		`رُوجع في <time class="reviewed-date" datetime="2025-01-15">15 جانفي 2025</time>`,
	)

	// Publish rev2 with a newer review date; reader switches to rev2's date.
	rev2 := f.approved(p.lessonID, readerDoc("TEST Leçon v2", "fr"), "fr", nil)
	d2 := time.Date(2026, time.November, 24, 14, 0, 0, 0, time.UTC)
	backdateReviewForTest(t, f.db, rev2.ID, d2)
	f.publish(rev2)

	w = f.get(f.student, lessonPath(p.publicID))
	wantPage(t, "lesson rev2", w, http.StatusOK,
		`Relue le <time class="reviewed-date" datetime="2026-11-24">24 novembre 2026</time>`,
	)
	wantAbsent(t, "lesson rev2", w, `datetime="2025-01-15"`)

	// Restoring rev1 (LRN-009) shows rev1's review date, not rev2's.
	rev2ID := rev2.ID
	if _, err := f.rs.Restore(context.Background(), f.admin.id, rev1.ID, &rev2ID); err != nil {
		t.Fatal(err)
	}
	w = f.get(f.student, lessonPath(p.publicID))
	wantPage(t, "lesson restored rev1", w, http.StatusOK,
		`Relue le <time class="reviewed-date" datetime="2025-01-15">15 janvier 2025</time>`,
	)
	wantAbsent(t, "lesson restored rev1", w, `datetime="2026-11-24"`)
}

func TestAdminDueForReviewEndpointAuthorizationAndFilters(t *testing.T) {
	f := newReader(t)

	rev1 := f.approved(0, readerDoc("TEST Ancienne leçon", "fr"), "fr", nil)
	oldDate := time.Now().UTC().Add(-400 * 24 * time.Hour).Truncate(time.Second)
	backdateReviewForTest(t, f.db, rev1.ID, oldDate)
	pOld := f.publish(rev1)

	revFresh := f.approved(0, readerDoc("TEST Nouvelle leçon", "fr"), "fr", nil)
	backdateReviewForTest(t, f.db, revFresh.ID, time.Now().UTC().Add(-time.Minute))
	f.publish(revFresh)

	// Server-side administrator-only authorization check.
	wantStatus(t, "anonymous", f.api(apiUser{}, http.MethodGet, "/api/admin/lessons/due-review", nil), http.StatusUnauthorized, "unauthenticated")
	for name, u := range map[string]apiUser{
		"student":   f.student,
		"author":    f.author,
		"reviewer":  f.reviewer,
		"publisher": f.publisher,
	} {
		wantStatus(t, name, f.api(u, http.MethodGet, "/api/admin/lessons/due-review", nil), http.StatusForbidden, "forbidden")
	}

	// Invalid query parameters are rejected for administrators.
	for _, raw := range []string{
		"/api/admin/lessons/due-review?unknown=1",
		"/api/admin/lessons/due-review?maxAgeDays=-1",
		"/api/admin/lessons/due-review?maxAgeDays=abc",
		"/api/admin/lessons/due-review?subject=BAD",
		"/api/admin/lessons/due-review?subject=%zz",
		"/api/admin/lessons/due-review?maxAgeDays=0;subject=test-math",
	} {
		wantStatus(t, raw, f.api(f.admin, http.MethodGet, raw, nil), http.StatusBadRequest, "invalid_request")
	}

	// Default age returns only the old lesson, with private no-store cache headers.
	w := f.api(f.admin, http.MethodGet, "/api/admin/lessons/due-review", nil)
	wantStatus(t, "admin due list", w, http.StatusOK, "")
	if cc := w.Header().Get("Cache-Control"); cc != "private, no-store" {
		t.Errorf("Cache-Control = %q, want private, no-store", cc)
	}
	body := decodeInto[dueReviewBody](t, w)
	if body.MaxAgeDays != review.DefaultReReviewAgeDays {
		t.Errorf("maxAgeDays = %d, want %d", body.MaxAgeDays, review.DefaultReReviewAgeDays)
	}
	if len(body.Lessons) != 1 {
		t.Fatalf("expected 1 due lesson, got %+v", body.Lessons)
	}
	got := body.Lessons[0]
	if got.PublicID != pOld.publicID || got.RevisionID != rev1.ID || got.RevisionNumber != 1 || !got.DueByAge || got.DueByCurriculum {
		t.Errorf("unexpected due lesson entry: %+v", got)
	}

	// Disabling age check (maxAgeDays=0) returns 0 lessons until a curriculum change happens.
	w = f.api(f.admin, http.MethodGet, "/api/admin/lessons/due-review?maxAgeDays=0", nil)
	wantStatus(t, "maxAgeDays=0", w, http.StatusOK, "")
	body = decodeInto[dueReviewBody](t, w)
	if body.MaxAgeDays != 0 || len(body.Lessons) != 0 {
		t.Fatalf("expected empty curriculum-only list, got %+v", body)
	}

	// Adding an official chapter to test-math marks both published lessons due by curriculum.
	f.chapter(f.subject, "test-new-chapter")
	w = f.api(f.admin, http.MethodGet, "/api/admin/lessons/due-review?maxAgeDays=0&subject=test-math", nil)
	wantStatus(t, "after chapter add", w, http.StatusOK, "")
	body = decodeInto[dueReviewBody](t, w)
	if len(body.Lessons) != 2 {
		t.Fatalf("expected 2 lessons due after curriculum change, got %+v", body.Lessons)
	}
	for _, item := range body.Lessons {
		if item.DueByAge || !item.DueByCurriculum || item.CurriculumChangedAt == nil {
			t.Errorf("expected curriculum-due item, got %+v", item)
		}
	}
}
