// What models cost (docs/adr/0026), as the console says it.

const usd = new Intl.NumberFormat('en-US', { style: 'currency', currency: 'USD' });
const perMillionUSD = new Intl.NumberFormat('en-US', { style: 'currency', currency: 'USD', minimumFractionDigits: 2, maximumFractionDigits: 4 });

/** Dollars from cents: "$20.00". */
export const dollars = (cents: number): string => usd.format(cents / 100);

/** Dollars from millionths of one, to the cent, rounded up, as the budget
 *  counts them: what was spent never reads as less than it is. */
export const spent = (micros: number): string => dollars(Math.ceil(micros / 10_000));

/** A model's price, dollars per million tokens: "$0.10", "$0.075". */
export const perMillion = (d: number): string => perMillionUSD.format(d);

/** A count of tokens, short: "950", "240k", "1.2M". */
export function tokens(n: number): string {
  if (n < 1000) return String(n);
  if (n < 1_000_000) return `${n < 10_000 ? (n / 1000).toFixed(1).replace(/\.0$/, '') : Math.round(n / 1000)}k`;
  return `${(n / 1_000_000).toFixed(1).replace(/\.0$/, '')}M`;
}

/** Whether a script asks its automation's model: the server's own test
 *  (automation.AsksModel), so the form and the lists agree with it. */
export const asksModel = (script: string): boolean => /\bactions\s*\.\s*ask\s*\(/.test(script);
