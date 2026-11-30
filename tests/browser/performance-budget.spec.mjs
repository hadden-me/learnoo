import { test, expect } from '@playwright/test';
import { mkdirSync, writeFileSync } from 'node:fs';
import { aggregateSamples, checkBudgets, loadBudget, measureLessonLoad } from './performance-budget.mjs';

const delayRoute = (pattern, delayMs) => async page => {
  await page.route(pattern, async route => {
    await new Promise(resolve => setTimeout(resolve, delayMs));
    await route.continue();
  });
};

test('fixture lesson stays within the mobile performance budget', async ({ browser, baseURL }) => {
  const config = loadBudget();
  const url = `${baseURL}${config.target}`;
  const samples = [];

  for (let i = 0; i < config.profile.samples; i++) {
    const sample = await measureLessonLoad(browser, url, config.profile);
    expect(sample.externalRequests, 'lesson page must not make external requests').toEqual([]);
    expect(sample.failedRequests, 'all lesson assets must load with 2xx status').toEqual([]);
    expect(sample.formulaCount, 'fixture lesson must contain formulas').toBeGreaterThan(0);
    expect(sample.renderedMathCount, 'every formula must render').toBe(sample.totalMathCount);
    expect(sample.mathErrors, 'no formula may fail to render').toBe(0);
    expect(sample.hasHorizontalOverflow, 'page must not overflow horizontally at 375 px').toBe(false);
    expect(sample.bytes.html, 'HTML transfer bytes must be measured').toBeGreaterThan(0);
    expect(sample.bytes.css, 'CSS transfer bytes must be measured').toBeGreaterThan(0);
    expect(sample.bytes.js, 'JS transfer bytes must be measured').toBeGreaterThan(0);
    expect(sample.bytes.fonts, 'KaTeX font transfer bytes must be measured').toBeGreaterThan(0);
    expect(sample.timing.textDisplayMs, 'FCP must be recorded').toBeGreaterThan(0);
    expect(sample.timing.formulasDisplayMs, 'formulas display time must follow FCP').toBeGreaterThanOrEqual(sample.timing.textDisplayMs);
    samples.push(sample);
  }

  const summary = aggregateSamples(samples);
  const report = {
    target: config.target,
    profile: config.profile,
    budgets: config.budgets,
    measured: summary,
    samples: samples.map(({ bytes, timing, cls, shiftCount, formulaCount }) => ({
      bytes,
      timing,
      cls,
      shiftCount,
      formulaCount,
    })),
    resources: samples[0].resources,
  };

  mkdirSync('test-results', { recursive: true });
  writeFileSync('test-results/mobile-performance-budget.json', `${JSON.stringify(report, null, 2)}\n`);
  await test.info().attach('mobile-performance-budget', {
    body: JSON.stringify(report, null, 2),
    contentType: 'application/json',
  });

  const violations = checkBudgets(summary, config.budgets);
  expect(violations, `Mobile performance budget exceeded:\n${violations.join('\n')}`).toEqual([]);
});

test('delayed unrelated image does not inflate formulasDisplayMs while still counted in bytes', async ({ browser, baseURL }) => {
  const config = loadBudget();
  const url = `${baseURL}${config.target}`;
  const fastProfile = {
    viewport: config.profile.viewport,
    network: { latencyMs: 0, downloadBytesPerSec: 10_000_000, uploadBytesPerSec: 10_000_000 },
  };
  const imageDelayMs = 1200;
  // Make the fixture image eager in both loads so it deterministically participates
  // in window.load without modifying application or fixture files.
  const makeImageEager = async page => {
    await page.route('**/lesson', async route => {
      const response = await route.fetch();
      const html = (await response.text()).replace(' loading="lazy"', '');
      await route.fulfill({ response, body: html });
    });
  };

  const baseline = await measureLessonLoad(browser, url, fastProfile, {
    beforeNavigate: makeImageEager,
  });
  const withSlowImage = await measureLessonLoad(browser, url, fastProfile, {
    beforeNavigate: async page => {
      await makeImageEager(page);
      await delayRoute('**/static/complex-plane.svg', imageDelayMs)(page);
    },
  });

  expect(withSlowImage.mathErrors).toBe(0);
  expect(withSlowImage.failedRequests).toEqual([]);
  expect(baseline.bytes.other, 'eager fixture image must be measured in baseline').toBeGreaterThan(0);
  expect(withSlowImage.bytes.other, 'slow image bytes must still be included after load').toBe(baseline.bytes.other);
  expect(withSlowImage.timing.loadEventEndMs - baseline.timing.loadEventEndMs, 'slow image must actually delay window.load').toBeGreaterThanOrEqual(900);
  expect(withSlowImage.timing.loadEventEndMs - withSlowImage.timing.formulasDisplayMs, 'formulasDisplayMs must be captured before the delayed image finishes window.load').toBeGreaterThanOrEqual(800);
  expect(withSlowImage.timing.formulasDisplayMs, 'unrelated slow image must not delay formulasDisplayMs').toBeLessThan(baseline.timing.formulasDisplayMs + 500);
});

test('delayed math script and delayed KaTeX font each increase formulasDisplayMs', async ({ browser, baseURL }) => {
  const config = loadBudget();
  const url = `${baseURL}${config.target}`;
  const fastProfile = {
    viewport: config.profile.viewport,
    network: { latencyMs: 0, downloadBytesPerSec: 10_000_000, uploadBytesPerSec: 10_000_000 },
  };
  const delayMs = 1000;

  const baseline = await measureLessonLoad(browser, url, fastProfile);
  const withSlowMathScript = await measureLessonLoad(browser, url, fastProfile, {
    beforeNavigate: delayRoute('**/static/math.js', delayMs),
  });
  const withSlowKatexFont = await measureLessonLoad(browser, url, fastProfile, {
    beforeNavigate: delayRoute('**/static/vendor/katex/fonts/KaTeX_Main-Regular.woff2', delayMs),
  });

  expect(withSlowMathScript.mathErrors).toBe(0);
  expect(withSlowKatexFont.mathErrors).toBe(0);
  expect(withSlowMathScript.timing.formulasDisplayMs - baseline.timing.formulasDisplayMs, 'delaying math.js must increase formulasDisplayMs').toBeGreaterThanOrEqual(750);
  expect(withSlowKatexFont.timing.formulasDisplayMs - baseline.timing.formulasDisplayMs, 'delaying a KaTeX font must increase formulasDisplayMs').toBeGreaterThanOrEqual(750);
});

test('budget check names the metric and value when any budget is exceeded', () => {
  const { budgets } = loadBudget();

  // Values equal to the limits pass.
  const atLimit = {
    bytes: { ...budgets.bytes, other: 0 },
    timing: { ...budgets.timing, mathRenderMs: 10 },
    cls: budgets.cls,
  };
  expect(checkBudgets(atLimit, budgets)).toEqual([]);

  // Exceeding each metric produces a failure naming that metric and its measured value.
  const overLimit = {
    bytes: {
      total: budgets.bytes.total + 123,
      html: budgets.bytes.html + 45,
      css: budgets.bytes.css + 67,
      js: budgets.bytes.js + 89,
      fonts: budgets.bytes.fonts + 11,
      other: 0,
    },
    timing: {
      textDisplayMs: budgets.timing.textDisplayMs + 250,
      formulasDisplayMs: budgets.timing.formulasDisplayMs + 500,
      mathRenderMs: 12,
    },
    cls: Number((budgets.cls + 0.05).toFixed(4)),
  };
  const violations = checkBudgets(overLimit, budgets);
  expect(violations).toHaveLength(8);
  expect(violations).toEqual(expect.arrayContaining([
    expect.stringContaining(`bytes.total: measured ${overLimit.bytes.total} B`),
    expect.stringContaining(`bytes.html: measured ${overLimit.bytes.html} B`),
    expect.stringContaining(`bytes.css: measured ${overLimit.bytes.css} B`),
    expect.stringContaining(`bytes.js: measured ${overLimit.bytes.js} B`),
    expect.stringContaining(`bytes.fonts: measured ${overLimit.bytes.fonts} B`),
    expect.stringContaining(`timing.textDisplayMs: measured ${overLimit.timing.textDisplayMs} ms`),
    expect.stringContaining(`timing.formulasDisplayMs: measured ${overLimit.timing.formulasDisplayMs} ms`),
    expect.stringContaining(`cls: measured ${overLimit.cls.toFixed(4)}`),
  ]));

  // Aggregation uses max for deterministic bytes/CLS and median for timings.
  const aggregated = aggregateSamples([
    { bytes: { html: 10, css: 20, js: 30, fonts: 40, other: 5, total: 105 }, timing: { textDisplayMs: 700, formulasDisplayMs: 2500, mathRenderMs: 10 }, cls: 0.001 },
    { bytes: { html: 12, css: 20, js: 35, fonts: 40, other: 5, total: 112 }, timing: { textDisplayMs: 900, formulasDisplayMs: 2900, mathRenderMs: 15 }, cls: 0.02 },
    { bytes: { html: 10, css: 25, js: 30, fonts: 41, other: 5, total: 111 }, timing: { textDisplayMs: 720, formulasDisplayMs: 2520, mathRenderMs: 11 }, cls: 0.002 },
  ]);
  expect(aggregated).toEqual({
    bytes: { html: 12, css: 25, js: 35, fonts: 41, other: 5, total: 112 },
    timing: { textDisplayMs: 720, formulasDisplayMs: 2520, mathRenderMs: 11 },
    cls: 0.02,
  });
});
