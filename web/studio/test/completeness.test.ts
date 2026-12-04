import casesSource from './contract/completeness.json?raw';
import { describe, expect, it } from 'vitest';
import { ApiError } from '../src/api/client';
import { checkSubmissionCompleteness, describeSubmissionCheck, parseServerSubmissionChecks } from '../src/schema/completeness';
import { parseLesson } from '../src/schema/lesson';

interface ContractCase {
  name: string;
  source: string;
  expected: { blockPath: string; code: string }[];
}

const cases: ContractCase[] = JSON.parse(casesSource);

describe('pre-submission completeness parity with Go (test/contract/completeness.json)', () => {
  // The same cases run through rendering.CheckSubmissionCompleteness in
  // internal/rendering/completeness_test.go.
  for (const c of cases) {
    it(c.name, () => {
      // Every case stays a valid draft so saving drafts is never blocked.
      const doc = parseLesson(c.source);
      const got = checkSubmissionCompleteness(doc);
      expect(got.map(({ blockPath, code }) => ({ blockPath, code }))).toEqual(c.expected);
      for (const check of got) {
        expect(check.message.length).toBeGreaterThan(0);
      }
    });
  }
});

describe('describeSubmissionCheck and parseServerSubmissionChecks', () => {
  it('names the block concerned in French', () => {
    const doc = parseLesson(
      JSON.stringify({
        schemaVersion: 1,
        title: 'Test',
        language: 'fr',
        status: 'unreviewed',
        objective: '',
        blocks: [
          { type: 'exercise', title: 'Application 1', children: [{ type: 'paragraph', children: [{ type: 'math', text: '\\frac{1}{' }] }] },
          { type: 'image', src: 'media:4', alt: 'IMG_001.jpg' },
        ],
      }),
    );
    const checks = checkSubmissionCompleteness(doc);
    const messages = checks.map((c) => describeSubmissionCheck(c, doc));
    expect(messages[0]).toContain('Objectif');
    expect(messages[1]).toContain('Bloc 1');
    expect(messages[1]).toContain('Application 1');
    expect(messages[2]).toContain('Bloc 1');
    expect(messages[2]).toContain('TeX');
    expect(messages[3]).toContain('Bloc 2');
    expect(messages[3]).toContain('nom de fichier');
  });

  it('extracts structured checks from 422 incomplete server errors only', () => {
    const err = new ApiError(422, 'incomplete', 'Incomplete.', null, {
      checks: [
        { blockPath: 'objective', code: 'objective_empty', message: 'The lesson objective is empty.' },
        { blockPath: 'blocks[0]', code: 'exercise_missing_solution', message: 'This exercise has no solution.' },
      ],
    });
    expect(parseServerSubmissionChecks(err)).toEqual([
      { blockPath: 'objective', code: 'objective_empty', message: 'The lesson objective is empty.' },
      { blockPath: 'blocks[0]', code: 'exercise_missing_solution', message: 'This exercise has no solution.' },
    ]);
    expect(parseServerSubmissionChecks(new ApiError(422, 'invalid_content', 'Bad.'))).toEqual([]);
    expect(parseServerSubmissionChecks(new Error('other'))).toEqual([]);
  });
});
