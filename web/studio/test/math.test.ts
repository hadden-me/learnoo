import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { act, createElement } from 'react';
import { createRoot } from 'react-dom/client';
import { NodeSelection } from '@tiptap/pm/state';
import katex from 'katex';
import { afterAll, beforeAll, describe, expect, it, vi } from 'vitest';
import { Inspector } from '../src/editor/Toolbar';
import { FIXTURES } from '../src/fixtures';
import { setLocale } from '../src/i18n';
import { READER_OPTIONS, loadKatex, readerOptions, renderTex, texErrorMessage, type Katex } from '../src/math';
import { parseLesson, serializeLesson } from '../src/schema/lesson';
import { createEditor, exportFrom, loadInto, roundTrip } from './helpers';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

// The KaTeX the reader serves: scripts/copy-katex.mjs copies it from the root package.
const KATEX = katex as unknown as Katex;
const page = window as { katex?: Katex };
beforeAll(() => {
  page.katex = KATEX;
});
afterAll(() => {
  delete page.katex;
});

const lesson = (blocks: unknown[]) => JSON.stringify({ schemaVersion: 1, title: 'Test technique', language: 'fr', status: 'unreviewed', objective: '', blocks });
const para = (...children: unknown[]) => ({ type: 'paragraph', children });
const math = (text: string) => ({ type: 'math', text });

function editorWith(blocks: unknown[]) {
  const editor = createEditor();
  loadInto(editor, parseLesson(lesson(blocks)));
  return editor;
}

const formulas = (root: HTMLElement) => [...root.querySelectorAll<HTMLElement>('.studio-math, .studio-math-block')];

function select(editor: ReturnType<typeof createEditor>, type: string, index = 0) {
  const found: number[] = [];
  editor.state.doc.descendants((node, pos) => {
    if (node.type.name === type) found.push(pos);
  });
  editor.view.dispatch(editor.state.tr.setSelection(NodeSelection.create(editor.state.doc, found[index])));
  return found[index];
}

describe('the reader’s KaTeX, version and options', () => {
  it('uses exactly the options of internal/rendering/static/math.js', () => {
    const source = readFileSync(resolve('../../internal/rendering/static/math.js'), 'utf8');
    const literal = source.match(/katex\.render\(source, node, (\{.*?\})\);/)?.[1];
    expect(literal).toBeDefined();
    const reader = (display: boolean) => new Function('node', `return (${literal});`)({ dataset: { display: String(display) } });
    for (const display of [true, false]) expect(readerOptions(display)).toEqual(reader(display));
    expect(READER_OPTIONS).toMatchObject({ trust: false, strict: 'error', throwOnError: true });
  });

  it('has no KaTeX of its own: it loads the build the application serves', () => {
    const studio = JSON.parse(readFileSync(resolve('package.json'), 'utf8'));
    expect({ ...studio.dependencies, ...studio.devDependencies }).not.toHaveProperty('katex');
    const root = JSON.parse(readFileSync(resolve('../../package.json'), 'utf8'));
    expect(katex.version).toBe(root.dependencies.katex);
  });

  it('gives each formula fresh macros, so a \\gdef never leaks into the next one', () => {
    expect(readerOptions(false).macros).not.toBe(readerOptions(false).macros);
    expect(renderTex(KATEX, '\\gdef\\leak{1}', false).ok).toBe(true);
    expect(renderTex(KATEX, '\\leak', false)).toEqual({ ok: false, message: 'Commande inconnue : \\leak' });
  });
});

describe('renderTex', () => {
  it('typesets inline and display formulas', () => {
    const inline = renderTex(KATEX, 'z=3+2i', false);
    const display = renderTex(KATEX, '|z|=\\sqrt{13}', true);
    expect(inline.ok && inline.node.querySelector('.katex')).toBeTruthy();
    expect(display.ok && display.node.querySelector('.katex-display')).toBeTruthy();
  });

  it.each([
    ['\\frac{1}{', 'Formule incomplète : « } » manquant à la fin.'],
    ['{a', 'Formule incomplète : « } » manquant à la fin.'],
    ['\\left( x', 'Formule incomplète : « \\right » manquant à la fin.'],
    ['a}', '« } » en trop.'],
    ['\\foo', 'Commande inconnue : \\foo'],
    ['x^1^2', 'Double exposant : regroupez-les entre accolades, par exemple x^{a+b}.'],
    ['x_1_2', 'Double indice : regroupez-les entre accolades, par exemple x_{i+1}.'],
    ['\\begin{matrix} a', 'Environnement non fermé : \\end{…} manquant.'],
    ['é', 'Caractère accentué dans une formule : écrivez-le dans \\text{…}.'],
    ['\\def\\a{\\a}\\a', 'Formule trop complexe : trop de remplacements de macros.'],
  ])('explains %s in French', (tex, message) => {
    expect(renderTex(KATEX, tex, false)).toEqual({ ok: false, message });
  });

  it('speaks the Arabic interface, keeping the TeX isolated', () => {
    setLocale('ar');
    try {
      expect(renderTex(KATEX, '\\foo', false)).toEqual({ ok: false, message: 'أمر غير معروف: \u2068\\foo\u2069' });
      const editor = editorWith([para(math('\\frac{1}{'))]);
      const [node] = formulas(editor.view.dom);
      expect(node.getAttribute('aria-label')).toBe('تعذّر عرض الصيغة: \u2068\\frac{1}{\u2069');
      expect(node.dataset.errorLabel).toBe('تعذّر عرض الصيغة:');
      expect(node.dir).toBe('ltr');
    } finally {
      setLocale('fr');
    }
  });

  it('keeps KaTeX’s own message for errors without a translation', () => {
    expect(texErrorMessage({ rawMessage: 'Invalid color: blu' })).toBe('Formule invalide : Invalid color: blu');
    expect(texErrorMessage(new Error('Math assets unavailable'))).toBe('Formule non rendue.');
  });

  it('never renders untrusted commands', () => {
    for (const tex of ['\\href{https://evil.test}{x}', '\\url{https://evil.test}', '\\includegraphics{x.png}']) {
      const result = renderTex(KATEX, tex, false);
      const html = result.ok ? result.node.innerHTML : '';
      expect(html).not.toMatch(/<a\b|<img\b|evil\.test"/);
    }
    expect(renderTex(KATEX, '\\htmlClass{evil}{x}', false)).toEqual({ ok: false, message: 'Commande HTML non autorisée dans une formule.' });
  });
});

describe('formulas in the editor', () => {
  it('recovers existing formulas after the KaTeX script fails and is retried', async () => {
    delete page.katex;
    const editor = editorWith([para(math('x^2'))]);
    const first = document.head.querySelector<HTMLScriptElement>('script[src*="katex"]')!;
    first.dispatchEvent(new Event('error'));
    await Promise.resolve();
    const [node] = formulas(editor.view.dom);
    expect(node.getAttribute('aria-label')).toBe('Rendu des formules indisponible : x^2');
    const retry = loadKatex();
    const scripts = document.head.querySelectorAll<HTMLScriptElement>('script[src*="katex"]');
    expect(scripts).toHaveLength(2);
    page.katex = KATEX;
    scripts[1].dispatchEvent(new Event('load'));
    await retry;
    expect(node.querySelector('.katex')).not.toBeNull();
    expect(node.getAttribute('aria-label')).toBeNull();
    document.head.replaceChildren();
  });

  it('typesets every formula of the complex-numbers fixture', () => {
    const editor = createEditor();
    loadInto(editor, parseLesson(FIXTURES[0].source));
    const nodes = formulas(editor.view.dom);
    expect(nodes.length).toBeGreaterThan(0);
    for (const node of nodes) {
      expect(node.classList).toContain('studio-math-typeset');
      expect(node.querySelector('.katex')).not.toBeNull();
      expect(node.dir).toBe('ltr');
    }
    expect(editor.view.dom.querySelector('.math-error')).toBeNull();
  });

  it('flags a formula KaTeX refuses as the reader does, keeping its TeX', () => {
    const editor = editorWith([para({ type: 'text', text: 'Avant ' }, math('\\frac{1}{'))]);
    const [node] = formulas(editor.view.dom);
    expect(node.classList).toContain('math-error');
    expect(node.textContent).toBe('\\frac{1}{');
    expect(node.getAttribute('aria-label')).toBe('Formule non rendue : \\frac{1}{');
    expect(node.dataset.error).toBe('Formule incomplète : « } » manquant à la fin.');
    expect(node.dataset.errorLabel).toBe('Formule non rendue :');
  });

  it('flags the failure fixture’s malformed formula', () => {
    const editor = createEditor();
    loadInto(editor, parseLesson(FIXTURES[2].source));
    expect(editor.view.dom.querySelectorAll('.math-error').length).toBeGreaterThan(0);
  });

  it('keeps the placeholder of an empty formula', () => {
    const editor = createEditor();
    editor.commands.setContent({ type: 'doc', content: [{ type: 'paragraph', content: [{ type: 'inlineMath', attrs: { latex: '' } }] }, { type: 'displayMath', attrs: { latex: '' } }] });
    const [inline, block] = formulas(editor.view.dom);
    expect(inline.textContent).toBe('∅');
    expect(block.textContent).toBe('∅ formule vide');
    expect(editor.view.dom.querySelector('.math-error, .katex')).toBeNull();
  });

  it('keeps formulas left-to-right inside an Arabic paragraph', () => {
    const editor = editorWith([{ type: 'paragraph', lang: 'ar', dir: 'rtl', children: [{ type: 'text', text: 'نكتب ' }, math('z=3+2i')] }]);
    const paragraph = editor.view.dom.querySelector('p')!;
    expect(paragraph.dir).toBe('rtl');
    const [node] = formulas(paragraph);
    expect(node.dir).toBe('ltr');
    expect(node.querySelector('.katex')).not.toBeNull();
  });

  it('redraws a formula when its TeX changes and keeps it selected', () => {
    const editor = editorWith([para(math('\\frac{1}{'))]);
    const pos = select(editor, 'inlineMath');
    editor.view.dispatch(editor.state.tr.setNodeAttribute(pos, 'latex', '\\frac{1}{2}'));
    const [node] = formulas(editor.view.dom);
    expect(node.classList).not.toContain('math-error');
    expect(node.classList).toContain('studio-math-typeset');
    expect(node.classList).toContain('ProseMirror-selectednode');
    expect(node.getAttribute('aria-label')).toBeNull();
  });

  it('renders only the formula being edited, even among a hundred', () => {
    const render = vi.spyOn(KATEX, 'render');
    const editor = editorWith([...Array.from({ length: 100 }, (_, i) => para({ type: 'text', text: `Ligne ${i} ` }, math(`x_{${i}}^2`))), { type: 'displayMath', text: '\\sum_{k=0}^{99} x_k' }]);
    expect(render).toHaveBeenCalledTimes(101);
    render.mockClear();
    const pos = select(editor, 'inlineMath', 42);
    editor.view.dispatch(editor.state.tr.setNodeAttribute(pos, 'latex', 'y_{42}'));
    expect(render).toHaveBeenCalledTimes(1);
    render.mockRestore();
  });
});

describe('the saved lesson is unchanged', () => {
  it('keeps the spaces around a formula’s TeX through save and reopen', () => {
    const source = lesson([para(math('  x^2\t')), { type: 'displayMath', text: '\n\\frac{1}{2}  ' }]);
    const { result } = roundTrip(source);
    expect(result.errors).toEqual([]);
    expect(result.document).toEqual(JSON.parse(source));
  });

  for (const fixture of FIXTURES) {
    it(`${fixture.id}: round trip with typeset formulas is identical`, () => {
      const { result } = roundTrip(fixture.source);
      expect(result.errors).toEqual([]);
      expect(serializeLesson(result.document)).toBe(JSON.stringify(JSON.parse(fixture.source), null, 2));
    });
  }

  it('the editor’s HTML (clipboard) still carries the TeX, not KaTeX’s markup', () => {
    const editor = editorWith([para(math('z=3+2i')), { type: 'displayMath', text: '\\frac{1}{2}' }]);
    const html = editor.getHTML();
    expect(html).toContain('data-latex="z=3+2i"');
    expect(html).toContain('data-latex="\\frac{1}{2}"');
    expect(html).not.toContain('katex');
    expect(exportFrom(editor, { title: 'T', language: 'fr', objective: '' }).document.blocks).toEqual([para(math('z=3+2i')), { type: 'displayMath', text: '\\frac{1}{2}' }]);
  });
});

describe('the inspector’s TeX field', () => {
  async function inspect(blocks: unknown[], type: string) {
    const editor = editorWith(blocks);
    select(editor, type);
    const host = document.createElement('div');
    document.body.append(host);
    const root = createRoot(host);
    await act(async () => root.render(createElement(Inspector, { editor: editor as never })));
    return { editor, host, root };
  }

  it('shows the preview once a later KaTeX load succeeds', async () => {
    delete page.katex;
    const { host, root } = await inspect([para(math('x^2'))], 'inlineMath');
    const first = document.head.querySelector<HTMLScriptElement>('script[src*="katex"]')!;
    await act(async () => first.dispatchEvent(new Event('load')));
    expect(host.textContent).toContain('Aperçu de la formule indisponible');
    await act(async () => {
      const retry = loadKatex();
      const scripts = document.head.querySelectorAll<HTMLScriptElement>('script[src*="katex"]');
      expect(scripts).toHaveLength(2);
      page.katex = KATEX;
      scripts[1].dispatchEvent(new Event('load'));
      await retry;
    });
    expect(host.querySelector('.tex-preview .katex')).not.toBeNull();
    await act(async () => root.unmount());
    host.remove();
    document.head.replaceChildren();
  });

  it('shows the typeset formula under the TeX as it changes', async () => {
    const { editor, host, root } = await inspect([{ type: 'displayMath', text: '|z|=\\sqrt{13}' }], 'displayMath');
    const textarea = host.querySelector<HTMLTextAreaElement>('textarea.tex')!;
    expect(textarea.value).toBe('|z|=\\sqrt{13}');
    expect(host.querySelector('.tex-preview .katex-display')).not.toBeNull();
    expect(textarea.getAttribute('aria-invalid')).toBe('false');
    await act(async () => editor.view.dispatch(editor.state.tr.setNodeAttribute(0, 'latex', 'x^1^2')));
    expect(host.querySelector('.tex-preview')).toBeNull();
    const error = host.querySelector('.tex-error')!;
    expect(error.textContent).toBe('Double exposant : regroupez-les entre accolades, par exemple x^{a+b}.');
    expect(textarea.getAttribute('aria-invalid')).toBe('true');
    expect(textarea.getAttribute('aria-describedby')).toBe(error.id);
    await act(async () => root.unmount());
    host.remove();
  });

  it('writes what the author types into the formula, unchanged', async () => {
    const { editor, host, root } = await inspect([para(math('a'))], 'inlineMath');
    const textarea = host.querySelector<HTMLTextAreaElement>('textarea.tex')!;
    const typed = '  \\frac{a}{b} ';
    await act(async () => {
      Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value')!.set!.call(textarea, typed);
      textarea.dispatchEvent(new Event('input', { bubbles: true }));
    });
    let latex = '';
    editor.state.doc.descendants((node) => {
      if (node.type.name === 'inlineMath') latex = node.attrs.latex;
    });
    expect(latex).toBe(typed);
    expect(host.querySelector('.tex-preview .katex')).not.toBeNull();
    await act(async () => root.unmount());
    host.remove();
  });
});
