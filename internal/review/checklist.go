package review

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/hadden-me/learnoo/internal/lessons"
)

// ActiveChecklistVersion is the current lesson review checklist version
// (migrations/0018_review_checklist.sql). Items and wording are proposed v1
// defaults pending maintainer and teacher confirmation (issue #60).
const ActiveChecklistVersion = 1

// Proposed v1 checklist item codes, in display order.
const (
	ChecklistMathematicalAccuracy  = "mathematical_accuracy"
	ChecklistCurriculumAlignment   = "curriculum_alignment"
	ChecklistLanguageClarity       = "language_clarity"
	ChecklistExercisesAndSolutions = "exercises_and_solutions"
	ChecklistMediaRights           = "media_rights"
)

// Checklist item answer values stored in review_decisions.checklist_answers.
const (
	ChecklistConfirmed = "confirmed"
	ChecklistFailed    = "failed"
)

var (
	// ErrChecklistIncomplete means an approval was attempted without confirming
	// every item of the active review checklist.
	ErrChecklistIncomplete = errors.New("every checklist item must be confirmed before approval")
	// ErrInvalidChecklist means the checklist version, item code or answer
	// value is not valid for the active checklist.
	ErrInvalidChecklist = errors.New("invalid review checklist")
)

var checklistVersions = map[int][]string{
	1: {
		ChecklistMathematicalAccuracy,
		ChecklistCurriculumAlignment,
		ChecklistLanguageClarity,
		ChecklistExercisesAndSolutions,
		ChecklistMediaRights,
	},
}

// Checklist is the versioned structured checklist recorded with a review decision.
type Checklist = lessons.ReviewChecklist

// ChecklistItems returns a copy of the ordered item codes for version, or nil
// when version is unknown.
func ChecklistItems(version int) []string {
	items, ok := checklistVersions[version]
	if !ok {
		return nil
	}
	return slices.Clone(items)
}

// CompleteChecklist returns the active checklist with every item confirmed.
func CompleteChecklist() *Checklist {
	allowed := checklistVersions[ActiveChecklistVersion]
	items := make(map[string]string, len(allowed))
	for _, k := range allowed {
		items[k] = ChecklistConfirmed
	}
	return &Checklist{Version: ActiveChecklistVersion, Items: items}
}

// EmptyChecklist returns the active checklist with no items marked.
func EmptyChecklist() *Checklist {
	return &Checklist{Version: ActiveChecklistVersion, Items: map[string]string{}}
}

// FailedChecklist returns the active checklist with the named items marked
// failed.
func FailedChecklist(failed ...string) *Checklist {
	items := make(map[string]string, len(failed))
	for _, k := range failed {
		items[k] = ChecklistFailed
	}
	return &Checklist{Version: ActiveChecklistVersion, Items: items}
}

// ValidateChecklist checks checklist against action ("approve" or
// "request_changes") and returns the version and canonical JSON object bytes
// to store in review_decisions.
func ValidateChecklist(action string, checklist *Checklist) (int, []byte, error) {
	if checklist == nil {
		if action == ActionApprove {
			return 0, nil, ErrChecklistIncomplete
		}
		checklist = EmptyChecklist()
	}
	allowed, ok := checklistVersions[checklist.Version]
	if !ok || checklist.Version != ActiveChecklistVersion {
		return 0, nil, fmt.Errorf("%w: unsupported version %d", ErrInvalidChecklist, checklist.Version)
	}
	clean := make(map[string]string, len(checklist.Items))
	for k, v := range checklist.Items {
		if !slices.Contains(allowed, k) {
			return 0, nil, fmt.Errorf("%w: unknown item %q", ErrInvalidChecklist, k)
		}
		if v != ChecklistConfirmed && v != ChecklistFailed {
			return 0, nil, fmt.Errorf("%w: invalid status %q for item %q", ErrInvalidChecklist, v, k)
		}
		clean[k] = v
	}
	if action == ActionApprove {
		for _, k := range allowed {
			if clean[k] != ChecklistConfirmed {
				return 0, nil, fmt.Errorf("%w: item %q is not confirmed", ErrChecklistIncomplete, k)
			}
		}
	}
	raw, err := json.Marshal(clean)
	if err != nil {
		return 0, nil, fmt.Errorf("encode checklist answers: %w", err)
	}
	return checklist.Version, raw, nil
}
