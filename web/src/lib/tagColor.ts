/** A tag's fill, from its name, so a tag has the same colour on every
 *  screen: gray, blue, purple or pink. Never green, orange or red, which are
 *  the AI's, a warning's and danger's; nor yellow, a highlight's. For
 *  style:--tag-bg on a .tag. */
const FILLS = ['gray', 'blue', 'purple', 'pink'] as const;

export function tagFill(tag: string): (typeof FILLS)[number] {
  let h = 0;
  for (const ch of tag.trim().toLowerCase()) h = (Math.imul(h, 31) + ch.codePointAt(0)!) >>> 0;
  return FILLS[h % FILLS.length];
}

export function tagColor(tag: string): string {
  return `var(--c-${tagFill(tag)}-bg)`;
}
