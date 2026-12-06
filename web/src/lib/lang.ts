/** The language a page is written in, when the app should know: Georgian
 *  when most of the letters near its start are, so the page reads with
 *  Georgian leading while the app around it stays as it is. Undefined
 *  otherwise, which leaves the page in the app's own language. */
export function pageLang(text: string): 'ka' | undefined {
  const letters = text.slice(0, 2000).match(/\p{L}/gu) ?? [];
  if (letters.length === 0) return undefined;
  const georgian = letters.filter((c) => c >= 'ა' && c <= 'ჿ').length;
  return georgian * 2 > letters.length ? 'ka' : undefined;
}
