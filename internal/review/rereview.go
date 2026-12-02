package review

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/hadden-me/learnoo/internal/permissions"
	"github.com/jackc/pgx/v5"
)

const (
	// DefaultReReviewAgeDays is the proposed default re-review age in days
	// (issue #63; awaiting maintainer confirmation). Callers may override it.
	DefaultReReviewAgeDays = 365
	// DefaultReReviewAge is DefaultReReviewAgeDays as a duration.
	DefaultReReviewAge = DefaultReReviewAgeDays * 24 * time.Hour
	// MaxReReviewAgeDays bounds a caller-supplied maximum review age.
	MaxReReviewAgeDays = 36500
	// MaxDueLessons bounds one due-for-review listing defensively.
	MaxDueLessons = 200
)

// ErrInvalidFilter means DueForReviewOptions contains an invalid age or subject filter.
var ErrInvalidFilter = errors.New("invalid due-for-review filter")

var subjectCodePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// ValidSubjectCode reports whether code matches the catalogue subject code syntax.
func ValidSubjectCode(code string) bool { return subjectCodePattern.MatchString(code) }

// DueForReviewOptions configures Store.DueForReview.
type DueForReviewOptions struct {
	// MaxAge marks published lessons whose currently published revision was
	// approved at least MaxAge ago. Zero uses DefaultReReviewAge unless
	// DisableAgeCheck is true.
	MaxAge time.Duration
	// DisableAgeCheck disables the age threshold so only lessons whose
	// approval predates a recorded curriculum change for their subject are
	// listed.
	DisableAgeCheck bool
	// SubjectCode optionally restricts the list to one subject code.
	SubjectCode string
	// Now overrides the reference time for the age check when non-zero;
	// zero uses the database transaction time now().
	Now time.Time
}

// NormalizeDueForReviewOptions validates opts and applies DefaultReReviewAge
// when MaxAge is zero and DisableAgeCheck is false.
func NormalizeDueForReviewOptions(opts DueForReviewOptions) (DueForReviewOptions, error) {
	if opts.SubjectCode != "" && !ValidSubjectCode(opts.SubjectCode) {
		return DueForReviewOptions{}, fmt.Errorf("%w: invalid subject code", ErrInvalidFilter)
	}
	if opts.DisableAgeCheck {
		if opts.MaxAge < 0 {
			return DueForReviewOptions{}, fmt.Errorf("%w: max age must not be negative", ErrInvalidFilter)
		}
		opts.MaxAge = 0
		return opts, nil
	}
	if opts.MaxAge < 0 || opts.MaxAge > MaxReReviewAgeDays*24*time.Hour {
		return DueForReviewOptions{}, fmt.Errorf("%w: max age must be between 0 and %d days", ErrInvalidFilter, MaxReReviewAgeDays)
	}
	if opts.MaxAge == 0 {
		opts.MaxAge = DefaultReReviewAge
	}
	return opts, nil
}

// DueLesson is a currently published lesson that is due for re-review because
// its published revision's approval is older than the configured age, older
// than a recorded curriculum change for its subject, or both.
type DueLesson struct {
	LessonID            int64
	PublicID            string
	SubjectCode         string
	Language            string
	Title               string
	RevisionID          int64
	RevisionNumber      int
	ApprovedBy          int64
	ApproverName        string
	ApprovedAt          time.Time
	DueByAge            bool
	DueByCurriculum     bool
	CurriculumChangedAt *time.Time
}

// DueForReview lists currently published lessons (reader_published_lessons:
// not archived, published revision approved and not withdrawn) whose published
// revision's approval is older than the configured age or predates a recorded
// curriculum change for the lesson's subject, oldest approval first, at most
// MaxDueLessons.
//
// Recorded curriculum changes for a subject are:
//   - an effective curriculum edition state change (current_since,
//     superseded_at or retired_at on a non-draft curriculum_editions row
//     assigned to the subject);
//   - retirement of the subject or any of its chapters;
//   - addition of an official chapter to the subject (catalogue_audit
//     add_chapter).
//
// Display-only catalogue renames and reorders (migrations/0012) and in-progress
// draft curriculum editions do not mark lessons as due for re-review.
//
// Requires an active administrator (permissions.UserActor) or a local operator
// (permissions.OperatorAs), checked inside the transaction before any lookup.
func (s *Store) DueForReview(ctx context.Context, actor permissions.Actor, opts DueForReviewOptions) ([]DueLesson, error) {
	var out []DueLesson
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := permissions.Authorize(ctx, tx, actor); err != nil {
			return err
		}
		norm, err := NormalizeDueForReviewOptions(opts)
		if err != nil {
			return err
		}
		var refNow *time.Time
		if !norm.Now.IsZero() {
			t := norm.Now.UTC()
			refNow = &t
		}
		rows, err := tx.Query(ctx, `
			WITH published AS (
				SELECT p.lesson_id,
				       p.public_id::text AS public_id,
				       sj.code AS subject_code,
				       p.language,
				       p.title,
				       p.revision_id,
				       lr.revision_number,
				       d.reviewer_id AS approved_by,
				       rv.display_name AS approver_name,
				       d.decided_at AS approved_at,
				       greatest(
				           sj.retired_at,
				           (SELECT max(ch.retired_at)
				              FROM chapters ch
				             WHERE ch.subject_id = p.subject_id),
				           (SELECT max(ca.occurred_at)
				              FROM catalogue_audit ca
				             WHERE ca.subject_id = p.subject_id
				               AND ca.action = 'add_chapter'),
				           (SELECT max(greatest(e.current_since, e.superseded_at, e.retired_at))
				              FROM curriculum_assignments a
				              JOIN curriculum_editions e ON e.id = a.edition_id
				             WHERE a.subject_id = p.subject_id
				               AND e.state <> 'draft')
				       ) AS curriculum_changed_at
				  FROM reader_published_lessons p
				  JOIN subjects sj ON sj.id = p.subject_id
				  JOIN lesson_revisions lr ON lr.id = p.revision_id
				  JOIN review_decisions d ON d.revision_id = p.revision_id AND d.action = 'approve'
				  JOIN users rv ON rv.id = d.reviewer_id
				 WHERE ($1 = '' OR sj.code = $1)
			)
			SELECT lesson_id,
			       public_id,
			       subject_code,
			       language,
			       title,
			       revision_id,
			       revision_number,
			       approved_by,
			       approver_name,
			       approved_at,
			       ($2 AND approved_at <= coalesce($3::timestamptz, now()) - make_interval(secs => $4::double precision)) AS due_by_age,
			       (curriculum_changed_at IS NOT NULL AND approved_at < curriculum_changed_at) AS due_by_curriculum,
			       curriculum_changed_at
			  FROM published
			 WHERE ($2 AND approved_at <= coalesce($3::timestamptz, now()) - make_interval(secs => $4::double precision))
			    OR (curriculum_changed_at IS NOT NULL AND approved_at < curriculum_changed_at)
			 ORDER BY approved_at ASC, lesson_id ASC
			 LIMIT $5`,
			norm.SubjectCode, !norm.DisableAgeCheck, refNow, norm.MaxAge.Seconds(), MaxDueLessons)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (DueLesson, error) {
			var d DueLesson
			err := row.Scan(
				&d.LessonID, &d.PublicID, &d.SubjectCode, &d.Language, &d.Title,
				&d.RevisionID, &d.RevisionNumber, &d.ApprovedBy, &d.ApproverName, &d.ApprovedAt,
				&d.DueByAge, &d.DueByCurriculum, &d.CurriculumChangedAt,
			)
			return d, err
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []DueLesson{}
	}
	return out, nil
}
