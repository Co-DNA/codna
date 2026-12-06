import { syntaxTree } from '@codemirror/language';
import type { EditorState } from '@codemirror/state';

/** What the markdown parser calls code, markup or an address: places where
 *  typing is literal, so "[[" is two brackets and "/" is a slash. */
const LITERAL = new Set([
  'InlineCode', 'CodeText', 'FencedCode', 'CodeBlock', 'CodeInfo',
  'HTMLBlock', 'HTMLTag', 'CommentBlock', 'Comment', 'ProcessingInstructionBlock',
  'URL', 'Autolink', 'LinkReference', 'Frontmatter',
]);

/** Whether `pos` lies inside code, HTML or a URL. Looks at what precedes the
 *  position, as a character typed there would join it. */
export function inLiteral(state: EditorState, pos: number): boolean {
  for (let node: { name: string; parent: unknown } | null = syntaxTree(state).resolveInner(pos, -1); node; node = node.parent as typeof node) {
    if (LITERAL.has(node.name)) return true;
  }
  return false;
}
