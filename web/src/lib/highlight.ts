/** Syntax colour for fenced code, lazily.
 *
 * The parsers are CodeMirror's, so the reading view and the editor share one
 * token vocabulary (coloured once in app.css) and no second highlighting
 * library is shipped. Each language is its own chunk, fetched the first time
 * a page uses it; a page with no fences loads none of this. */
let languageData: Promise<typeof import('@codemirror/language-data')> | undefined;
let language: Promise<typeof import('@codemirror/language')> | undefined;
let lezer: Promise<typeof import('@lezer/highlight')> | undefined;

export async function highlightCodeBlocks(root: HTMLElement): Promise<void> {
  const blocks = Array.from(
    root.querySelectorAll<HTMLElement>('pre > code[class*="language-"]:not([data-highlighted])'),
  );
  if (blocks.length === 0) return;

  const [{ languages }, { LanguageDescription }, { highlightCode, classHighlighter }] = await Promise.all([
    (languageData ??= import('@codemirror/language-data')),
    (language ??= import('@codemirror/language')),
    (lezer ??= import('@lezer/highlight')),
  ]);

  for (const code of blocks) {
    if (!code.isConnected) return; // the reader has moved on
    const name = /language-([\w+#.-]+)/.exec(code.className)?.[1];
    const description = name ? LanguageDescription.matchLanguageName(languages, name, true) : null;
    if (!description) {
      code.dataset.highlighted = 'none';
      continue;
    }
    let support;
    try {
      support = await description.load();
    } catch {
      code.dataset.highlighted = 'none';
      continue;
    }
    if (!code.isConnected) return;

    const text = code.textContent ?? '';
    const tree = support.language.parser.parse(text);
    const fragment = document.createDocumentFragment();
    highlightCode(
      text,
      tree,
      classHighlighter,
      (chunk, classes) => {
        if (classes) {
          const span = document.createElement('span');
          span.className = classes;
          span.textContent = chunk;
          fragment.append(span);
        } else {
          fragment.append(chunk);
        }
      },
      () => fragment.append('\n'),
    );
    code.replaceChildren(fragment);
    code.dataset.highlighted = 'true';
  }
}
