import { readFileSync } from 'node:fs';

function assertPositiveNumber(value, name) {
  if (typeof value !== 'number' || !Number.isFinite(value) || value <= 0) {
    throw new Error(`Invalid performance budget setting ${name}: expected a positive number`);
  }
}

function assertNonNegativeNumber(value, name) {
  if (typeof value !== 'number' || !Number.isFinite(value) || value < 0) {
    throw new Error(`Invalid performance budget setting ${name}: expected a non-negative number`);
  }
}

export function loadBudget(fileURL = new URL('./performance-budget.json', import.meta.url)) {
  const config = JSON.parse(readFileSync(fileURL, 'utf8'));
  if (!config || typeof config !== 'object') {
    throw new Error('Invalid performance budget file: expected a JSON object');
  }
  if (typeof config.target !== 'string' || !config.target.startsWith('/')) {
    throw new Error('Invalid performance budget setting target: expected a path starting with /');
  }
  const { profile, budgets } = config;
  assertPositiveNumber(profile?.viewport?.width, 'profile.viewport.width');
  assertPositiveNumber(profile?.viewport?.height, 'profile.viewport.height');
  assertNonNegativeNumber(profile?.network?.latencyMs, 'profile.network.latencyMs');
  assertPositiveNumber(profile?.network?.downloadBytesPerSec, 'profile.network.downloadBytesPerSec');
  assertPositiveNumber(profile?.network?.uploadBytesPerSec, 'profile.network.uploadBytesPerSec');
  if (!Number.isInteger(profile?.samples) || profile.samples < 1) {
    throw new Error('Invalid performance budget setting profile.samples: expected an integer >= 1');
  }
  for (const key of ['total', 'html', 'css', 'js', 'fonts']) {
    assertPositiveNumber(budgets?.bytes?.[key], `budgets.bytes.${key}`);
  }
  assertPositiveNumber(budgets?.timing?.textDisplayMs, 'budgets.timing.textDisplayMs');
  assertPositiveNumber(budgets?.timing?.formulasDisplayMs, 'budgets.timing.formulasDisplayMs');
  assertNonNegativeNumber(budgets?.cls, 'budgets.cls');
  return config;
}

export function classifyResource(cdpType) {
  switch (cdpType) {
    case 'Document':
      return 'html';
    case 'Stylesheet':
      return 'css';
    case 'Script':
      return 'js';
    case 'Font':
      return 'fonts';
    default:
      return 'other';
  }
}

export function median(values) {
  if (!values.length) throw new Error('Cannot compute median of an empty array');
  const sorted = [...values].sort((a, b) => a - b);
  const mid = Math.floor(sorted.length / 2);
  return sorted.length % 2 === 1 ? sorted[mid] : (sorted[mid - 1] + sorted[mid]) / 2;
}

export function aggregateSamples(samples) {
  if (!samples.length) throw new Error('At least one sample is required');
  const bytes = {};
  for (const key of ['html', 'css', 'js', 'fonts', 'other', 'total']) {
    bytes[key] = Math.max(...samples.map(s => s.bytes[key]));
  }
  const timing = {
    textDisplayMs: Math.round(median(samples.map(s => s.timing.textDisplayMs))),
    formulasDisplayMs: Math.round(median(samples.map(s => s.timing.formulasDisplayMs))),
    mathRenderMs: Number(median(samples.map(s => s.timing.mathRenderMs)).toFixed(2)),
  };
  const cls = Number(Math.max(...samples.map(s => s.cls)).toFixed(6));
  return { bytes, timing, cls };
}

export function checkBudgets(measured, budgets) {
  const failures = [];
  for (const key of ['total', 'html', 'css', 'js', 'fonts']) {
    const actual = measured.bytes[key];
    const limit = budgets.bytes[key];
    if (actual > limit) {
      failures.push(`bytes.${key}: measured ${actual} B exceeds budget ${limit} B (+${actual - limit} B)`);
    }
  }
  for (const key of ['textDisplayMs', 'formulasDisplayMs']) {
    const actual = measured.timing[key];
    const limit = budgets.timing[key];
    if (actual > limit) {
      failures.push(`timing.${key}: measured ${actual} ms exceeds budget ${limit} ms (+${actual - limit} ms)`);
    }
  }
  if (measured.cls > budgets.cls) {
    failures.push(`cls: measured ${measured.cls.toFixed(4)} exceeds budget ${budgets.cls.toFixed(4)} (+${(measured.cls - budgets.cls).toFixed(4)})`);
  }
  return failures;
}

export async function measureLessonLoad(browser, url, profile, options = {}) {
  const origin = new URL(url).origin;
  const context = await browser.newContext({ viewport: profile.viewport });
  try {
    const page = await context.newPage();
    const client = await context.newCDPSession(page);
    await client.send('Network.enable');
    await client.send('Network.setCacheDisabled', { cacheDisabled: true });
    await client.send('Network.emulateNetworkConditions', {
      offline: false,
      latency: profile.network.latencyMs,
      downloadThroughput: profile.network.downloadBytesPerSec,
      uploadThroughput: profile.network.uploadBytesPerSec,
    });

    const externalRequests = [];
    const failedRequests = [];
    const tracked = new Map();

    client.on('Network.requestWillBeSent', event => {
      try {
        if (new URL(event.request.url).origin !== origin) {
          externalRequests.push(event.request.url);
        }
      } catch {
        externalRequests.push(event.request.url);
      }
    });
    client.on('Network.responseReceived', event => {
      tracked.set(event.requestId, {
        path: new URL(event.response.url).pathname,
        type: event.type,
        category: classifyResource(event.type),
        status: event.response.status,
        bytes: 0,
      });
      if (event.response.status < 200 || event.response.status >= 300) {
        failedRequests.push(`${event.response.status} ${event.response.url}`);
      }
    });
    client.on('Network.loadingFinished', event => {
      const record = tracked.get(event.requestId);
      if (record) record.bytes = event.encodedDataLength;
    });
    client.on('Network.loadingFailed', event => {
      failedRequests.push(`failed ${event.errorText} (${event.requestId})`);
    });

    await page.addInitScript(() => {
      let sessionValue = 0;
      let sessionEntries = [];
      let resolveFormulasReady;
      const formulasReady = new Promise(resolve => { resolveFormulasReady = resolve; });

      window.__learnooPerf = {
        cls: 0,
        fcpMs: 0,
        formulasDisplayMs: 0,
        shiftCount: 0,
        formulasReady,
      };

      new PerformanceObserver(list => {
        for (const entry of list.getEntries()) {
          if (entry.hadRecentInput) continue;
          window.__learnooPerf.shiftCount++;
          const first = sessionEntries[0];
          const prev = sessionEntries[sessionEntries.length - 1];
          if (sessionEntries.length > 0 && entry.startTime - prev.startTime < 1000 && entry.startTime - first.startTime < 5000) {
            sessionValue += entry.value;
            sessionEntries.push(entry);
          } else {
            sessionValue = entry.value;
            sessionEntries = [entry];
          }
          if (sessionValue > window.__learnooPerf.cls) {
            window.__learnooPerf.cls = sessionValue;
          }
        }
      }).observe({ type: 'layout-shift', buffered: true });

      new PerformanceObserver(list => {
        for (const entry of list.getEntries()) {
          if (entry.name === 'first-contentful-paint') {
            window.__learnooPerf.fcpMs = entry.startTime;
          }
        }
      }).observe({ type: 'paint', buffered: true });

      // Record formula readiness and paint inside the page, independent of
      // window.load (unrelated images) and Playwright IPC round trips.
      let paintCaptureStarted = false;
      const isMathSettled = () => {
        if (!window.learnooMetrics) return false;
        const total = document.querySelectorAll('.math').length;
        if (total === 0) return true;
        const settled = document.querySelectorAll('.math[data-rendered="true"], .math.math-error').length;
        return settled === total;
      };

      const startPaintCapture = () => {
        if (paintCaptureStarted || !isMathSettled()) return false;
        paintCaptureStarted = true;
        (async () => {
          // Allow one animation frame so style/layout discovers all @font-face
          // rules referenced by the newly inserted .katex markup.
          await new Promise(resolve => requestAnimationFrame(resolve));
          while (true) {
            await document.fonts.ready;
            if (![...document.fonts].some(font => font.status === 'loading')) break;
          }
          // Wait for the paint commit after KaTeX markup and fonts are ready.
          await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
          window.__learnooPerf.formulasDisplayMs = performance.now();
          resolveFormulasReady(window.__learnooPerf.formulasDisplayMs);
        })();
        return true;
      };

      const watchForMath = () => {
        if (startPaintCapture()) return;
        const observer = new MutationObserver(() => {
          if (startPaintCapture()) observer.disconnect();
        });
        observer.observe(document.documentElement, {
          subtree: true,
          childList: true,
          attributes: true,
          attributeFilter: ['data-rendered', 'class'],
        });
      };

      if (document.readyState === 'loading') {
        document.addEventListener('DOMContentLoaded', watchForMath, { once: true });
      } else {
        watchForMath();
      }
    });

    if (options.beforeNavigate) {
      await options.beforeNavigate(page, client);
    }

    // Wait for full document load separately so all subresources are included in byte accounting.
    await page.goto(url, { waitUntil: 'load' });
    await page.locator('.katex').first().waitFor({ state: 'visible' });

    const pageMetrics = await page.evaluate(async () => {
      await window.__learnooPerf.formulasReady;
      const mathNodes = document.querySelectorAll('.math');
      const renderedMathCount = document.querySelectorAll('.math[data-rendered="true"]').length;
      const metrics = window.learnooMetrics || { mathMs: 0, formulaCount: 0, errors: -1 };
      const nav = performance.getEntriesByType('navigation')[0];
      return {
        fcpMs: window.__learnooPerf.fcpMs,
        formulasDisplayMs: window.__learnooPerf.formulasDisplayMs,
        loadEventEndMs: nav ? nav.loadEventEnd : 0,
        mathRenderMs: metrics.mathMs,
        formulaCount: metrics.formulaCount,
        mathErrors: metrics.errors,
        totalMathCount: mathNodes.length,
        renderedMathCount,
        cls: window.__learnooPerf.cls,
        shiftCount: window.__learnooPerf.shiftCount,
        hasHorizontalOverflow: document.documentElement.scrollWidth > window.innerWidth,
      };
    });

    const bytes = { html: 0, css: 0, js: 0, fonts: 0, other: 0, total: 0 };
    const resources = [];
    for (const record of tracked.values()) {
      bytes[record.category] += record.bytes;
      bytes.total += record.bytes;
      resources.push({ path: record.path, type: record.type, category: record.category, bytes: record.bytes });
    }

    return {
      bytes,
      timing: {
        textDisplayMs: Math.round(pageMetrics.fcpMs),
        formulasDisplayMs: Math.round(pageMetrics.formulasDisplayMs),
        loadEventEndMs: Math.round(pageMetrics.loadEventEndMs),
        mathRenderMs: Number(pageMetrics.mathRenderMs.toFixed(2)),
      },
      cls: Number(pageMetrics.cls.toFixed(6)),
      shiftCount: pageMetrics.shiftCount,
      formulaCount: pageMetrics.formulaCount,
      mathErrors: pageMetrics.mathErrors,
      totalMathCount: pageMetrics.totalMathCount,
      renderedMathCount: pageMetrics.renderedMathCount,
      hasHorizontalOverflow: pageMetrics.hasHorizontalOverflow,
      externalRequests,
      failedRequests,
      resources,
    };
  } finally {
    await context.close();
  }
}
