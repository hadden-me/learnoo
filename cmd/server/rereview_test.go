package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/hadden-me/learnoo/internal/lessons"
	"github.com/hadden-me/learnoo/internal/review"
	"github.com/jackc/pgx/v5"
)

func TestParseListDueReviewArgs(t *testing.T) {
	opts, err := parseListDueReviewArgs(nil)
	if err != nil || opts.MaxAge != review.DefaultReReviewAge || opts.DisableAgeCheck || opts.SubjectCode != "" {
		t.Fatalf("defaults: %+v err=%v", opts, err)
	}
	opts, err = parseListDueReviewArgs([]string{"-max-age-days", "0", "-subject", "test-math"})
	if err != nil || !opts.DisableAgeCheck || opts.MaxAge != 0 || opts.SubjectCode != "test-math" {
		t.Fatalf("flags: %+v err=%v", opts, err)
	}
	for name, args := range map[string][]string{
		"positional":      {"extra"},
		"negative age":    {"-max-age-days", "-1"},
		"too large age":   {"-max-age-days", "36501"},
		"invalid subject": {"-subject", "BAD_SUBJECT"},
	} {
		if _, err := parseListDueReviewArgs(args); err == nil {
			t.Errorf("%s: expected error for %v", name, args)
		}
	}
}

func TestWriteDueLessons(t *testing.T) {
	var buf bytes.Buffer
	writeDueLessons(&buf, nil)
	if got := buf.String(); got != "no published lessons due for re-review\n" {
		t.Fatalf("empty output = %q", got)
	}

	buf.Reset()
	curAt := time.Date(2026, time.November, 1, 8, 0, 0, 0, time.UTC)
	writeDueLessons(&buf, []review.DueLesson{{
		PublicID:            "0b6b1f8e-3c1a-4c55-9a51-2f1a0c9e7d10",
		RevisionNumber:      2,
		SubjectCode:         "test-math",
		Language:            "fr",
		Title:               "TEST Nombres complexes",
		ApprovedAt:          time.Date(2025, time.January, 15, 10, 0, 0, 0, time.UTC),
		DueByAge:            true,
		DueByCurriculum:     true,
		CurriculumChangedAt: &curAt,
	}})
	want := "0b6b1f8e-3c1a-4c55-9a51-2f1a0c9e7d10  rev 2  test-math  fr  reviewed 2025-01-15  due:age,curriculum(2026-11-01)  TEST Nombres complexes\n"
	if buf.String() != want {
		t.Fatalf("got:\n%q\nwant:\n%q", buf.String(), want)
	}
}

func TestListDueReviewCLI(t *testing.T) {
	c := newCLI(t)
	ctx := context.Background()

	c.ok("", "add-subject", "-code", "test-math")
	c.ok("simulated-password-1\n", "create-user", "-email", "author@example.test", "-name", "TEST Author")
	c.ok("simulated-password-1\n", "create-user", "-email", "reviewer@example.test", "-name", "TEST Reviewer")
	c.ok("simulated-password-1\n", "create-user", "-email", "publisher@example.test", "-name", "TEST Publisher")
	c.ok("", "grant", "-email", "author@example.test", "-permission", "author")
	c.ok("", "grant", "-email", "reviewer@example.test", "-permission", "reviewer", "-subject", "test-math")
	c.ok("", "grant", "-email", "publisher@example.test", "-permission", "publisher")

	var subjectID, authorID, reviewerID, publisherID int64
	if err := c.pool.QueryRow(ctx, `SELECT id FROM subjects WHERE code = 'test-math'`).Scan(&subjectID); err != nil {
		t.Fatal(err)
	}
	for email, dst := range map[string]*int64{
		"author@example.test":    &authorID,
		"reviewer@example.test":  &reviewerID,
		"publisher@example.test": &publisherID,
	} {
		if err := c.pool.QueryRow(ctx, `SELECT id FROM users WHERE email = $1`, email).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}

	doc, _ := json.Marshal(map[string]any{
		"schemaVersion": 1, "title": "TEST CLI Lesson", "language": "fr", "status": "unreviewed",
		"objective": "TEST objective",
		"blocks":    []any{map[string]any{"type": "paragraph", "children": []any{map[string]any{"type": "text", "text": "TEST"}}}},
	})
	ls := lessons.NewStore(c.pool)
	rs := review.NewStore(c.pool)
	rev, err := ls.CreateLesson(ctx, authorID, lessons.NewLesson{
		SubjectID: subjectID, Language: "fr", Fields: lessons.Fields{Content: doc},
	})
	if err != nil {
		t.Fatal(err)
	}
	if rev, err = ls.Submit(ctx, authorID, rev.ID, rev.Version); err != nil {
		t.Fatal(err)
	}
	if rev, err = rs.Approve(ctx, reviewerID, rev.ID, "", review.CompleteChecklist()); err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Publish(ctx, publisherID, rev.ID); err != nil {
		t.Fatal(err)
	}

	// Brand new lesson -> none due.
	wantContains(t, c.ok("", "list-due-review"), "no published lessons due for re-review")

	// Backdate approval to >365 days ago -> due by age.
	err = pgx.BeginFunc(ctx, c.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `ALTER TABLE review_decisions DISABLE TRIGGER zz_guard_review_decisions_append_only`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE review_decisions SET decided_at = '2024-05-01T12:00:00Z' WHERE revision_id = $1`, rev.ID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `ALTER TABLE review_decisions ENABLE TRIGGER zz_guard_review_decisions_append_only`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	out := c.ok("", "list-due-review", "-subject", "test-math")
	for _, want := range []string{"rev 1", "test-math", "reviewed 2024-05-01", "due:age", "TEST CLI Lesson"} {
		if !strings.Contains(out, want) {
			t.Errorf("list-due-review output lacks %q:\n%s", want, out)
		}
	}

	// Invalid args fail before touching database.
	if _, err := c.run("", "list-due-review", "-max-age-days", "-5"); err == nil {
		t.Fatal("expected error for negative -max-age-days")
	}
	if _, err := c.run("", "list-due-review", "extra"); err == nil {
		t.Fatal("expected error for extra positional argument")
	}
}
