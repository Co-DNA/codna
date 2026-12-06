/** A suggested change read as prose: the unified diff of a page (one line
 *  per paragraph, as markdown is written) turned into the paragraphs it
 *  changes, each with the words taken out and put in marked where they are.
 *  A reviewer reads "Within the first three months 90 days" with the one
 *  struck and the other underlined, not a red line over a green one. */

export type Piece = { kind: 'same' | 'add' | 'del'; text: string };

/** One changed paragraph, or run of lines changed together, under the
 *  heading nearest above it in the diff's context, when there is one. */
export interface DiffBlock {
  heading?: string;
  pieces: Piece[];
}

// Words (letters, marks, digits, and the apostrophes and hyphens inside
// them, in any script), runs of white space, and each other character alone:
// "Step 2." is "Step", " ", "2", ".".
const TOKEN = /\s+|[\p{L}\p{M}\p{N}_]+(?:['’-][\p{L}\p{M}\p{N}_]+)*|[^\s]/gu;

/** Past this many cells the comparison costs more than it shows: the change
 *  is shown as the old text out and the new text in. */
const MAX_CELLS = 1_000_000;

export function tokens(text: string): string[] {
  return text.match(TOKEN) ?? [];
}

/** The words of a and b, each kept, taken out or put in: a longest common
 *  subsequence of tokens, with the white space between two changes folded
 *  into them, so a replaced phrase reads as one phrase out and one in. */
export function diffWords(a: string, b: string): Piece[] {
  const x = tokens(a);
  const y = tokens(b);
  const n = x.length;
  const m = y.length;
  if (n === 0 && m === 0) return [];
  if (n === 0) return [{ kind: 'add', text: b }];
  if (m === 0) return [{ kind: 'del', text: a }];
  if ((n + 1) * (m + 1) > MAX_CELLS) return [{ kind: 'del', text: a }, { kind: 'add', text: b }];

  // lcs[i][j]: the longest common subsequence of x[i..] and y[j..].
  const w = m + 1;
  const lcs = new Int32Array((n + 1) * w);
  for (let i = n - 1; i >= 0; i--) {
    for (let j = m - 1; j >= 0; j--) {
      lcs[i * w + j] = x[i] === y[j] ? lcs[(i + 1) * w + j + 1] + 1 : Math.max(lcs[(i + 1) * w + j], lcs[i * w + j + 1]);
    }
  }
  const raw: Piece[] = [];
  const push = (kind: Piece['kind'], text: string) => {
    const last = raw[raw.length - 1];
    if (last && last.kind === kind) last.text += text;
    else raw.push({ kind, text });
  };
  let i = 0;
  let j = 0;
  while (i < n && j < m) {
    if (x[i] === y[j]) {
      push('same', x[i]);
      i++;
      j++;
    } else if (lcs[(i + 1) * w + j] >= lcs[i * w + j + 1]) {
      push('del', x[i++]);
    } else {
      push('add', y[j++]);
    }
  }
  while (i < n) push('del', x[i++]);
  while (j < m) push('add', y[j++]);
  return fold(raw);
}

// A change, then white space, then a change, and so on: one stretch. Where
// it took something out and put something in, its white space joins both, so
// "three months" → "90 days" is one phrase each way rather than two words
// struck and two underlined in turn.
function fold(raw: Piece[]): Piece[] {
  const out: Piece[] = [];
  let k = 0;
  while (k < raw.length) {
    if (raw[k].kind === 'same') {
      out.push(raw[k++]);
      continue;
    }
    // From this change to the last one reached through white space alone.
    let last = k;
    let p = k + 1;
    while (p < raw.length) {
      if (raw[p].kind !== 'same') last = p;
      else if (!(/^\s+$/.test(raw[p].text) && raw[p + 1] && raw[p + 1].kind !== 'same')) break;
      p++;
    }
    const stretch = raw.slice(k, last + 1);
    if (stretch.some((x) => x.kind === 'del') && stretch.some((x) => x.kind === 'add')) {
      out.push({ kind: 'del', text: stretch.filter((x) => x.kind !== 'add').map((x) => x.text).join('') });
      out.push({ kind: 'add', text: stretch.filter((x) => x.kind !== 'del').map((x) => x.text).join('') });
    } else {
      out.push(...stretch);
    }
    k = last + 1;
  }
  return out;
}

// A heading line in markdown, without its #s.
const HEADING = /^#{1,6}\s+(.*?)\s*#*\s*$/;

/** The blocks a unified diff changes. Lines kept as they were are not shown,
 *  except that the heading nearest above a change names where it is; blank
 *  lines at either end of a change are dropped. */
export function wordDiff(unified: string): DiffBlock[] {
  const blocks: DiffBlock[] = [];
  let heading: string | undefined;
  let dels: string[] = [];
  let adds: string[] = [];

  const flush = () => {
    if (dels.length === 0 && adds.length === 0) return;
    const a = trimBlank(dels).join('\n');
    const b = trimBlank(adds).join('\n');
    dels = [];
    adds = [];
    if (a === '' && b === '') return;
    // A heading changed is itself where the change is.
    const own = HEADING.test(a) || HEADING.test(b);
    blocks.push({ heading: own ? undefined : heading, pieces: diffWords(a, b) });
  };

  // The file header ("--- before", "+++ after") is only what comes before
  // the first hunk. Inside one, "----" is a removed --- rule, "--- note" a
  // removed "-- note", and "+++i;" an added "++i;".
  let inHunk = false;
  for (const line of unified.split('\n')) {
    if (!inHunk && (line.startsWith('---') || line.startsWith('+++'))) continue;
    if (line.startsWith('\\')) continue; // "\ No newline at end of file"
    if (line.startsWith('@@')) {
      flush();
      heading = undefined;
      inHunk = true;
      continue;
    }
    if (line.startsWith('-')) {
      dels.push(line.slice(1));
    } else if (line.startsWith('+')) {
      adds.push(line.slice(1));
    } else {
      flush();
      const text = line.startsWith(' ') ? line.slice(1) : line;
      const h = HEADING.exec(text);
      if (h) heading = h[1];
    }
  }
  flush();
  return blocks;
}

function trimBlank(lines: string[]): string[] {
  let start = 0;
  let end = lines.length;
  while (start < end && lines[start].trim() === '') start++;
  while (end > start && lines[end - 1].trim() === '') end--;
  return lines.slice(start, end);
}
