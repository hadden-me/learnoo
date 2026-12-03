// Canonical preview: the HTML comes from POST /api/preview (the production
// renderer, byte for byte the reader's lesson markup, allowlisted and escaped
// by the server). It is placed in the page, styled by the reader's own
// stylesheets (scoped at build time, see vite.config.ts) and its formulas are
// typeset with the KaTeX the application serves, with the reader's options
// (math.ts). Same origin only: no iframe, no external request.

import { t } from './i18n';
import { readerOptions, type Katex } from './math';

export { loadKatex } from './math';

/** Typesets every .math element like the reader; returns the number of formulas that could not be rendered. */
export function typeset(root: HTMLElement, katex: Katex | null): number {
  let errors = 0;
  for (const node of root.querySelectorAll<HTMLElement>('.math')) {
    const source = node.textContent ?? '';
    try {
      if (!katex) throw new Error('Math assets unavailable');
      katex.render(source, node, readerOptions(node.dataset.display === 'true'));
      node.dataset.rendered = 'true';
    } catch {
      node.textContent = source;
      node.classList.add('math-error');
      node.setAttribute('aria-label', `Formule non rendue : ${source}`);
      errors++;
    }
  }
  return errors;
}

/**
 * The reader's click-to-load video button would embed YouTube, which the
 * Studio's policy does not allow (no frames, no external requests). In the
 * preview it is disabled and says so.
 */
export function disableVideos(root: HTMLElement) {
  for (const button of root.querySelectorAll<HTMLButtonElement>('.video-load')) {
    button.disabled = true;
    button.title = t('shell.previewVideoTitle');
    const note = document.createElement('p');
    note.className = 'preview-video-note';
    note.textContent = t('shell.previewVideoNote');
    button.after(note);
  }
}
