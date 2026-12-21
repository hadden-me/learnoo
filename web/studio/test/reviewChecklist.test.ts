import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import {
  ACTIVE_CHECKLIST_VERSION,
  CHECKLIST_V1_ITEMS,
  RecordedChecklist,
  buildChecklistPayload,
  checklistItemLabel,
  completeChecklist,
  emptyChecklistState,
  failedChecklistItems,
  orderedChecklistEntries,
  unconfirmedChecklistItems,
} from '../src/editorial/checklist';
import { setLocale } from '../src/i18n';

describe('lesson review checklist helpers', () => {
  it('starts unset and requires all 5 active v1 items to be confirmed', () => {
    const state = emptyChecklistState();
    expect(ACTIVE_CHECKLIST_VERSION).toBe(1);
    expect(CHECKLIST_V1_ITEMS).toHaveLength(5);
    expect(unconfirmedChecklistItems(state)).toEqual([...CHECKLIST_V1_ITEMS]);
    expect(failedChecklistItems(state)).toEqual([]);
    expect(buildChecklistPayload(state)).toEqual({ version: 1, items: {} });

    const partial = { ...state, mathematical_accuracy: 'confirmed' as const, exercises_and_solutions: 'failed' as const };
    expect(unconfirmedChecklistItems(partial)).toEqual(['curriculum_alignment', 'language_clarity', 'exercises_and_solutions', 'media_rights']);
    expect(failedChecklistItems(partial)).toEqual(['exercises_and_solutions']);
    expect(buildChecklistPayload(partial)).toEqual({
      version: 1,
      items: { mathematical_accuracy: 'confirmed', exercises_and_solutions: 'failed' },
    });

    const fullState = {
      mathematical_accuracy: 'confirmed' as const,
      curriculum_alignment: 'confirmed' as const,
      language_clarity: 'confirmed' as const,
      exercises_and_solutions: 'confirmed' as const,
      media_rights: 'confirmed' as const,
    };
    expect(unconfirmedChecklistItems(fullState)).toEqual([]);
    expect(buildChecklistPayload(fullState)).toEqual(completeChecklist());
  });

  it('matches the Go checklist item codes and active version in internal/review/checklist.go', () => {
    const goSource = readFileSync(resolve(__dirname, '../../../internal/review/checklist.go'), 'utf8');
    expect(goSource).toContain(`ActiveChecklistVersion = ${ACTIVE_CHECKLIST_VERSION}`);
    for (const code of CHECKLIST_V1_ITEMS) {
      expect(goSource).toContain(`"${code}"`);
    }
  });

  it('orders known v1 items first and falls back to raw code for future versions', () => {
    const ordered = orderedChecklistEntries({
      version: 2,
      items: {
        future_criterion: 'confirmed',
        media_rights: 'confirmed',
        mathematical_accuracy: 'failed',
      },
    });
    expect(ordered).toEqual([
      { code: 'mathematical_accuracy', status: 'failed' },
      { code: 'media_rights', status: 'confirmed' },
      { code: 'future_criterion', status: 'confirmed' },
    ]);
    expect(checklistItemLabel('future_criterion')).toBe('future_criterion');
  });

  it('renders RecordedChecklist in French and Arabic without leaking empty checklists', () => {
    setLocale('fr');
    expect(renderToStaticMarkup(createElement(RecordedChecklist, { checklist: { version: 1, items: {} } }))).toBe('');
    const frHtml = renderToStaticMarkup(
      createElement(RecordedChecklist, {
        checklist: { version: 1, items: { mathematical_accuracy: 'failed', media_rights: 'confirmed' } },
      }),
    );
    expect(frHtml).toContain('version 1');
    expect(frHtml).toContain('Exactitude mathématique');
    expect(frHtml).toContain('À corriger');
    expect(frHtml).toContain('Droits des images et vidéos vérifiés');
    expect(frHtml).toContain('Confirmé');

    setLocale('ar');
    const arHtml = renderToStaticMarkup(
      createElement(RecordedChecklist, {
        checklist: { version: 1, items: { mathematical_accuracy: 'failed', media_rights: 'confirmed' } },
      }),
    );
    expect(arHtml).toContain('الإصدار 1');
    expect(arHtml).toContain('الدقّة الرياضية');
    expect(arHtml).toContain('يحتاج تصحيحًا');
    expect(arHtml).toContain('التحقّق من حقوق الصور ومقاطع الفيديو');
    expect(arHtml).toContain('مُؤكَّد');
    setLocale('fr');
  });
});
