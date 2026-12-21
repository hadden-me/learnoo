// Structured lesson review checklist (issue #60, migrations/0018).
// Mirrors internal/review/checklist.go. Items and wording are proposed v1
// defaults pending maintainer and teacher confirmation; the server and
// database enforce the contract on every decision.
import type { ReviewChecklist, ReviewChecklistStatus } from '../api/client';
import { t } from '../i18n';

export const ACTIVE_CHECKLIST_VERSION = 1;

export const CHECKLIST_V1_ITEMS = [
  'mathematical_accuracy',
  'curriculum_alignment',
  'language_clarity',
  'exercises_and_solutions',
  'media_rights',
] as const;

export type ChecklistItemCode = (typeof CHECKLIST_V1_ITEMS)[number];

export type ChecklistChoice = 'unset' | ReviewChecklistStatus;

export type ChecklistState = Record<ChecklistItemCode, ChecklistChoice>;

export function emptyChecklistState(): ChecklistState {
  return {
    mathematical_accuracy: 'unset',
    curriculum_alignment: 'unset',
    language_clarity: 'unset',
    exercises_and_solutions: 'unset',
    media_rights: 'unset',
  };
}

export function completeChecklist(): ReviewChecklist {
  return {
    version: ACTIVE_CHECKLIST_VERSION,
    items: {
      mathematical_accuracy: 'confirmed',
      curriculum_alignment: 'confirmed',
      language_clarity: 'confirmed',
      exercises_and_solutions: 'confirmed',
      media_rights: 'confirmed',
    },
  };
}

export function buildChecklistPayload(state: ChecklistState): ReviewChecklist {
  const items: Record<string, ReviewChecklistStatus> = {};
  for (const code of CHECKLIST_V1_ITEMS) {
    const v = state[code];
    if (v !== 'unset') items[code] = v;
  }
  return { version: ACTIVE_CHECKLIST_VERSION, items };
}

export function unconfirmedChecklistItems(state: ChecklistState): ChecklistItemCode[] {
  return CHECKLIST_V1_ITEMS.filter((code) => state[code] !== 'confirmed');
}

export function failedChecklistItems(state: ChecklistState): ChecklistItemCode[] {
  return CHECKLIST_V1_ITEMS.filter((code) => state[code] === 'failed');
}

const ITEM_KEYS: Record<ChecklistItemCode, Parameters<typeof t>[0]> = {
  mathematical_accuracy: 'review.checklist.item.mathematical_accuracy',
  curriculum_alignment: 'review.checklist.item.curriculum_alignment',
  language_clarity: 'review.checklist.item.language_clarity',
  exercises_and_solutions: 'review.checklist.item.exercises_and_solutions',
  media_rights: 'review.checklist.item.media_rights',
};

export function checklistItemLabel(code: string): string {
  if (code in ITEM_KEYS) return t(ITEM_KEYS[code as ChecklistItemCode]);
  return code;
}

/** Ordered entries of a recorded checklist: known v1 items in display order first, then any future-version codes sorted. */
export function orderedChecklistEntries(checklist: ReviewChecklist): Array<{ code: string; status: ReviewChecklistStatus }> {
  const out: Array<{ code: string; status: ReviewChecklistStatus }> = [];
  const seen = new Set<string>();
  for (const code of CHECKLIST_V1_ITEMS) {
    const status = checklist.items[code];
    if (status) {
      out.push({ code, status });
      seen.add(code);
    }
  }
  for (const code of Object.keys(checklist.items).sort()) {
    if (!seen.has(code)) out.push({ code, status: checklist.items[code] });
  }
  return out;
}

/** Read-only display of a recorded review checklist (Studio staff/author screens only; never public reader). */
export function RecordedChecklist({ checklist, compact = false }: { checklist: ReviewChecklist; compact?: boolean }) {
  const entries = orderedChecklistEntries(checklist);
  if (entries.length === 0) return null;
  return (
    <div className={compact ? 'recorded-checklist compact' : 'recorded-checklist'}>
      <p className="hint">{t('review.checklist.recordedHeading', { version: checklist.version })}</p>
      <ul className="checklist-summary">
        {entries.map(({ code, status }) => (
          <li key={code} className={status === 'failed' ? 'checklist-row-failed' : 'checklist-row-confirmed'}>
            <span className={`state ${status === 'failed' ? 'state-changes' : 'state-approved'}`}>
              {status === 'failed' ? t('review.checklist.status.failed') : t('review.checklist.status.confirmed')}
            </span>{' '}
            <span>{checklistItemLabel(code)}</span>
          </li>
        ))}
      </ul>
    </div>
  );
}
