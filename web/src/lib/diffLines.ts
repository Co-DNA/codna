/** The lines of a unified diff, each with what it is, for showing the diff
 *  as it is written (the edit-conflict panel's) with removals and additions
 *  coloured. */

export type LineKind = 'head' | 'hunk' | 'add' | 'del' | 'same';

export interface DiffLine {
  kind: LineKind;
  text: string;
}

/** Each line of unified with its kind. The file header ("--- before",
 *  "+++ after", and anything else above them) is only what comes before the
 *  first @@, as in wordDiff: inside a hunk "----" is a removed --- rule,
 *  "--- note" a removed "-- note", and "+++i;" an added "++i;". */
export function diffLines(unified: string): DiffLine[] {
  let inHunk = false;
  return unified.split('\n').map((text): DiffLine => {
    if (text.startsWith('@@')) {
      inHunk = true;
      return { kind: 'hunk', text };
    }
    if (!inHunk) return { kind: 'head', text };
    if (text.startsWith('-')) return { kind: 'del', text };
    if (text.startsWith('+')) return { kind: 'add', text };
    return { kind: 'same', text };
  });
}
