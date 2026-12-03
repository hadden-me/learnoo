// Formulas in the Studio, typeset exactly as the reader does it
// (internal/rendering/static/math.js): the KaTeX build the application serves,
// the reader's options and the reader's fallback for a formula KaTeX refuses.
// The preview, the editor and the inspector all go through this module;
// test/math.test.ts fails if READER_OPTIONS and math.js drift apart.
import type { NodeViewRenderer } from '@tiptap/core';
import { t } from './i18n';

export interface Katex {
  render(source: string, element: HTMLElement, options: Record<string, unknown>): void;
}

declare global {
  interface Window {
    katex?: Katex;
  }
}

/** The reader's KaTeX options, without displayMode and macros (see readerOptions). */
export const READER_OPTIONS = { output: 'htmlAndMathml', trust: false, strict: 'error', throwOnError: true, maxExpand: 200, maxSize: 20 } as const;

/** A new object on every call: KaTeX stores \gdef definitions in `macros`, which must not leak into the next formula. */
export const readerOptions = (displayMode: boolean) => ({ displayMode, ...READER_OPTIONS, macros: {} });

/** The URL the server gives for an asset in a meta element, if any and same-origin path. */
function assetURL(name: string, fallback: string): string {
  const url = document.querySelector<HTMLMetaElement>(`meta[name="${name}"]`)?.content ?? '';
  return url.startsWith('/') && !url.startsWith('//') ? url : fallback;
}

let loading: Promise<Katex | null> | null = null;
// Dispatched once KaTeX is available, so views drawn without it can redraw.
export const KATEX_LOADED = 'learnoo:katex-loaded';

/**
 * Loads the application's KaTeX once; resolves null (formulas left as source) if unavailable.
 * The server names KaTeX's fingerprinted, cacheable URLs in index.html
 * (<meta name="learnoo-katex-js|css">); the unversioned /static/ URLs (not
 * cached) are the fallback, for the development server.
 */
export function loadKatex(): Promise<Katex | null> {
  if (window.katex) return Promise.resolve(window.katex);
  loading ??= new Promise((resolve) => {
    const js = assetURL('learnoo-katex-js', '/static/vendor/katex/katex.min.js');
    const css = assetURL('learnoo-katex-css', '/static/vendor/katex/katex.min.css');
    if (!document.querySelector(`link[href="${css}"]`)) {
      const link = document.createElement('link');
      link.rel = 'stylesheet';
      link.href = css;
      document.head.append(link);
    }
    const script = document.createElement('script');
    script.src = js;
    script.onload = () => {
      const katex = window.katex ?? null;
      loading = null;
      if (katex) window.dispatchEvent(new Event(KATEX_LOADED));
      resolve(katex);
    };
    script.onerror = () => {
      loading = null;
      resolve(null);
    };
    document.head.append(script);
  });
  return loading;
}

export type TexResult = { ok: true; node: HTMLElement } | { ok: false; message: string };

/** Typesets TeX into a new element with the reader's options; nothing else is touched when KaTeX refuses it. */
export function renderTex(katex: Katex, tex: string, display: boolean): TexResult {
  const node = document.createElement(display ? 'div' : 'span');
  try {
    katex.render(tex, node, readerOptions(display));
    return { ok: true, node };
  } catch (error) {
    return { ok: false, message: texErrorMessage(error) };
  }
}

const STRICT = /^LaTeX-incompatible input and strict mode is set to 'error': (.*) \[(\w+)\]$/;

/** The author-facing explanation of a KaTeX error, in the interface language. */
export function texErrorMessage(error: unknown): string {
  const raw = (error as { rawMessage?: unknown } | null)?.rawMessage;
  if (typeof raw !== 'string') return t('lessons.math.error.generic');
  let m: RegExpMatchArray | null;
  if ((m = raw.match(/^Undefined control sequence: (.+)$/))) return t('lessons.math.error.unknownCommand', { command: m[1] });
  if ((m = raw.match(/^Unexpected end of input in a macro argument, expected '(.+)'$/) ?? raw.match(/^Expected '(.+)', got 'EOF'$/))) return t('lessons.math.error.incomplete', { missing: m[1] });
  if ((m = raw.match(/^Expected 'EOF', got '(.+)'$/))) return t('lessons.math.error.extra', { extra: m[1] });
  if (raw === 'Double superscript') return t('lessons.math.error.doubleSuperscript');
  if (raw === 'Double subscript') return t('lessons.math.error.doubleSubscript');
  if (raw.startsWith('Expected & or \\\\ or \\cr or \\end')) return t('lessons.math.error.unclosedEnv');
  if (raw.startsWith('Too many expansions')) return t('lessons.math.error.tooComplex');
  if ((m = raw.match(STRICT))) {
    if (m[2] === 'unicodeTextInMathMode') return t('lessons.math.error.accent');
    if (m[2] === 'htmlExtension') return t('lessons.math.error.html');
    return t('lessons.math.error.strict', { detail: m[1] });
  }
  return t('lessons.math.error.invalid', { detail: raw });
}

/** Draws a formula node: typeset, its placeholder when empty, or its TeX flagged as the reader does when KaTeX refuses it. */
function paintFormula(dom: HTMLElement, tex: string, display: boolean, katex: Katex | null, unavailable: boolean) {
  // classList, not className: ProseMirror marks the selected node with a class of its own.
  dom.classList.remove('studio-math-typeset', 'math-error');
  dom.removeAttribute('aria-label');
  delete dom.dataset.error;
  delete dom.dataset.errorLabel;
  dom.dataset.latex = tex;
  if (!tex.trim()) {
    dom.textContent = display ? t('lessons.chrome.emptyFormula') : '∅';
    dom.title = t('lessons.math.emptyTitle');
    return;
  }
  if (!katex) {
    dom.textContent = tex;
    dom.title = unavailable ? t('lessons.math.unavailableTitle') : t('lessons.chrome.formula');
    if (unavailable) {
      dom.classList.add('math-error');
      dom.dataset.errorLabel = t('lessons.math.unavailableLabel');
      dom.setAttribute('aria-label', t('lessons.math.unavailable', { tex }));
    }
    return;
  }
  const result = renderTex(katex, tex, display);
  if (result.ok) {
    dom.replaceChildren(...result.node.childNodes);
    dom.classList.add('studio-math-typeset');
    dom.title = tex;
  } else {
    dom.textContent = tex;
    dom.classList.add('math-error');
    dom.dataset.errorLabel = t('lessons.math.notRenderedLabel');
    dom.setAttribute('aria-label', t('lessons.math.notRendered', { tex }));
    dom.dataset.error = result.message;
    dom.title = result.message;
  }
}

/**
 * Shows a formula node typeset in the editor. Only the view changes: the node
 * keeps its TeX, and renderHTML (clipboard, getHTML) is unchanged. A view is
 * redrawn only when its own TeX changes.
 */
export function mathNodeView(display: boolean): NodeViewRenderer {
  return ({ node }) => {
    const dom = document.createElement(display ? 'div' : 'span');
    dom.className = display ? 'studio-math-block' : 'studio-math';
    dom.dir = 'ltr';
    dom.dataset.type = display ? 'display-math' : 'inline-math';
    let tex = String(node.attrs.latex ?? '');
    let destroyed = false;
    let waiting = false;
    let unavailable = false;
    const draw = () => {
      const katex = window.katex ?? null;
      paintFormula(dom, tex, display, katex, unavailable);
      if (katex || waiting || unavailable || !tex.trim()) return;
      waiting = true;
      void loadKatex().then((loaded) => {
        waiting = false;
        unavailable = loaded === null;
        if (!loaded && !destroyed) draw();
      });
    };
    const onLoaded = () => {
      unavailable = false;
      draw();
    };
    window.addEventListener(KATEX_LOADED, onLoaded);
    draw();
    return {
      dom,
      update: (updated) => {
        if (updated.type !== node.type) return false;
        const next = String(updated.attrs.latex ?? '');
        if (next !== tex) {
          tex = next;
          draw();
        }
        return true;
      },
      // KaTeX's own DOM changes are not edits; selection changes still reach the editor.
      ignoreMutation: (mutation) => mutation.type !== 'selection',
      destroy: () => {
        destroyed = true;
        window.removeEventListener(KATEX_LOADED, onLoaded);
      },
    };
  };
}
