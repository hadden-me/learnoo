import { act, createElement } from 'react';
import { createRoot } from 'react-dom/client';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Api, type Session } from '../src/api/client';
import { dueReviewQuery, type DueReviewLesson, type DueReviewResult } from '../src/api/editorial';
import { StudioContext, type Studio } from '../src/context';
import { AdminDueReviewPage, DUE_REVIEW_DEFAULT_DAYS, DUE_REVIEW_MAX_DAYS, parseDueReviewDays } from '../src/editorial/AdminPages';
import { NO_SPACES } from '../src/spaces';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

// Studio admin view for lessons due for re-review (issue #63). TEST values only.
const session: Session = {
  user: { id: 1, email: 'test-admin@example.test', displayName: 'TEST Admin' },
  csrfToken: 'tok-1',
  expiresAt: '2026-12-31T09:00:00Z',
};

const subjectsBody = {
  subjects: [
    { id: 1, code: 'test-math', nameFr: 'TEST Mathématiques', nameAr: 'TEST رياضيات', sortOrder: 0, retiredAt: null, chapters: [] },
    { id: 2, code: 'test-physique', nameFr: null, nameAr: null, sortOrder: 1, retiredAt: '2026-11-26T00:00:00Z', chapters: [] },
  ],
};

const sampleLesson = (over: Partial<DueReviewLesson> = {}): DueReviewLesson => ({
  lessonId: 10,
  publicId: '0b9c1d2e-0000-4000-8000-000000000010',
  subjectCode: 'test-math',
  language: 'fr',
  title: 'TEST Fonctions usuelles',
  revisionId: 22,
  revisionNumber: 2,
  approvedBy: 3,
  approverName: 'TEST Relecteur Karim',
  approvedAt: '2025-01-15T10:00:00Z',
  dueByAge: true,
  dueByCurriculum: true,
  curriculumChangedAt: '2026-11-26T08:30:00Z',
  ...over,
});

function mountPage(respond: (url: string) => [number, unknown]) {
  const calls: string[] = [];
  const fetch = vi.fn(async (url: string) => {
    calls.push(url);
    const [status, body] = url === '/api/auth/session' ? [200, session] : respond(url);
    return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
  });
  const studio: Studio = {
    api: new Api({ fetch: fetch as unknown as typeof globalThis.fetch }),
    session,
    isAuthor: false,
    spaces: { ...NO_SPACES, administrator: true },
    expired: false,
    accountChanged: false,
  };
  const host = document.createElement('div');
  document.body.appendChild(host);
  const root = createRoot(host);
  return { host, root, calls, studio };
}

function setInputValue(el: HTMLInputElement | HTMLSelectElement, value: string) {
  const proto = el instanceof HTMLSelectElement ? HTMLSelectElement.prototype : HTMLInputElement.prototype;
  const setter = Object.getOwnPropertyDescriptor(proto, 'value')?.set;
  setter?.call(el, value);
  el.dispatchEvent(new Event(el instanceof HTMLSelectElement ? 'change' : 'input', { bubbles: true }));
}

afterEach(() => {
  document.body.innerHTML = '';
});

describe('due-review helpers', () => {
  it('builds clean query strings and omits empty values', () => {
    expect(dueReviewQuery()).toBe('');
    expect(dueReviewQuery({ subject: '   ' })).toBe('');
    expect(dueReviewQuery({ maxAgeDays: 0 })).toBe('?maxAgeDays=0');
    expect(dueReviewQuery({ maxAgeDays: 90, subject: ' test-math ' })).toBe('?maxAgeDays=90&subject=test-math');
    expect(dueReviewQuery({ subject: 'test-physique' })).toBe('?subject=test-physique');
  });

  it('validates the maxAgeDays input against the server bounds', () => {
    expect(parseDueReviewDays('')).toEqual({ value: undefined });
    expect(parseDueReviewDays('   ')).toEqual({ value: undefined });
    expect(parseDueReviewDays('0')).toEqual({ value: 0 });
    expect(parseDueReviewDays(String(DUE_REVIEW_DEFAULT_DAYS))).toEqual({ value: 365 });
    expect(parseDueReviewDays(String(DUE_REVIEW_MAX_DAYS))).toEqual({ value: 36500 });
    for (const bad of ['-1', '01', '1.5', '36501', 'abc', '10 days']) {
      expect(parseDueReviewDays(bad), bad).toHaveProperty('error');
    }
  });
});

describe('AdminDueReviewPage', () => {
  it('loads due lessons, displays reasons and links, and filters by age and subject', async () => {
    const due: DueReviewResult = { maxAgeDays: 365, lessons: [sampleLesson()] };
    const { host, root, calls, studio } = mountPage((url) => {
      if (url === '/api/admin/catalogue') return [200, subjectsBody];
      if (url === '/api/admin/lessons/due-review') return [200, due];
      if (url === '/api/admin/lessons/due-review?maxAgeDays=0&subject=test-physique') return [200, { maxAgeDays: 0, lessons: [] }];
      return [404, { error: { code: 'not_found', message: 'not found' } }];
    });

    await act(async () => root.render(createElement(StudioContext.Provider, { value: studio }, createElement(AdminDueReviewPage))));
    expect(calls).toContain('/api/admin/lessons/due-review');
    expect(host.textContent).toContain('TEST Fonctions usuelles');
    expect(host.textContent).toContain('Ancienneté de relecture');
    expect(host.textContent).toContain('Programme modifié');
    expect(host.textContent).toContain('TEST Mathématiques');
    expect(host.textContent).toContain('TEST Relecteur Karim');
    expect(host.querySelector('a[href="/studio/publication/0b9c1d2e-0000-4000-8000-000000000010"]')).not.toBeNull();
    expect(host.querySelector('a[href="/learn/lessons/0b9c1d2e-0000-4000-8000-000000000010"]')).not.toBeNull();

    const ageInput = host.querySelector<HTMLInputElement>('#due-max-age')!;
    const subjectSelect = host.querySelector<HTMLSelectElement>('#due-subject')!;
    const form = host.querySelector<HTMLFormElement>('form.filters')!;
    expect(subjectSelect.textContent).toContain('test-physique (retirée)');

    await act(async () => {
      setInputValue(ageInput, '0');
      setInputValue(subjectSelect, 'test-physique');
    });
    await act(async () => {
      form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
    });
    expect(calls).toContain('/api/admin/lessons/due-review?maxAgeDays=0&subject=test-physique');
    expect(host.textContent).toContain('antérieure à un changement de programme');

    await act(async () => root.unmount());
  });

  it('rejects malformed maxAgeDays before calling the API and marks the field invalid', async () => {
    const { host, root, calls, studio } = mountPage((url) => {
      if (url === '/api/admin/catalogue') return [200, subjectsBody];
      return [200, { maxAgeDays: 365, lessons: [] }];
    });

    await act(async () => root.render(createElement(StudioContext.Provider, { value: studio }, createElement(AdminDueReviewPage))));
    const before = calls.filter((u) => u.startsWith('/api/admin/lessons/due-review')).length;

    const ageInput = host.querySelector<HTMLInputElement>('#due-max-age')!;
    const form = host.querySelector<HTMLFormElement>('form.filters')!;
    await act(async () => setInputValue(ageInput, '-5'));
    await act(async () => form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true })));

    expect(calls.filter((u) => u.startsWith('/api/admin/lessons/due-review')).length).toBe(before);
    expect(ageInput.getAttribute('aria-invalid')).toBe('true');
    expect(ageInput.getAttribute('aria-describedby')).toContain('due-max-age-error');
    expect(host.querySelector('#due-max-age-error')?.textContent).toContain('36 500');
    expect(document.activeElement).toBe(ageInput);

    await act(async () => root.unmount());
  });

  it('shows a retryable error banner on load failure and still renders if the catalogue fails', async () => {
    let attempts = 0;
    const { host, root, studio } = mountPage((url) => {
      if (url === '/api/admin/catalogue') return [500, { error: { code: 'internal', message: 'boom' } }];
      attempts += 1;
      if (attempts === 1) return [500, { error: { code: 'internal', message: 'boom' } }];
      return [200, { maxAgeDays: 365, lessons: [sampleLesson({ dueByAge: false, dueByCurriculum: true })] }];
    });

    await act(async () => root.render(createElement(StudioContext.Provider, { value: studio }, createElement(AdminDueReviewPage))));
    const alert = host.querySelector('[role="alert"]');
    expect(alert).not.toBeNull();
    expect(host.querySelector('#due-subject-error')).not.toBeNull();

    const retry = alert!.querySelector<HTMLButtonElement>('button')!;
    await act(async () => retry.click());
    expect(host.textContent).toContain('TEST Fonctions usuelles');
    expect(host.textContent).toContain('test-math');
    expect(host.textContent).toContain('Programme modifié');
    expect(host.textContent).not.toContain('Ancienneté de relecture');

    await act(async () => root.unmount());
  });
});
