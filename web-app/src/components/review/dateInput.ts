/**
 * Format typed or pasted date input as YYYY-MM-DD while the user types.
 *
 * Phones' numeric keypads have no dash, so the field uses the decimal pad and
 * accepts any of: digits only ("20261201"), dots or commas from that pad
 * ("2026.12.01" / "2026,12,01"), slashes or dashes. Separators after the year
 * and month become dashes; single-digit months/days followed by a separator
 * are zero-padded ("2026.1.5" -> "2026-01-05"). Anything that is not a
 * year-first date is returned unchanged so free text is never mangled.
 */
export function formatDateInput(raw: string): string {
  let value = raw.replace(/\s+/g, "");
  if (value === "") return "";
  // Digits only: ignore anything typed past the 8 a date needs.
  if (/^\d+$/.test(value)) value = value.slice(0, 8);
  if (!/^\d{1,4}([.,/-]?\d{0,2}){0,2}[.,/-]?$/.test(value)) {
    // Includes a trailing time or other text: leave it alone.
    return raw;
  }

  const year = value.slice(0, 4).replace(/\D/g, "");
  if (year.length < 4 || !/^\d{4}$/.test(value.slice(0, 4))) return value;
  let rest = value.slice(4);
  let out = year;

  for (let part = 0; part < 2; part++) {
    if (rest === "") return out;
    const hadSeparator = /^[.,/-]/.test(rest);
    if (hadSeparator) rest = rest.slice(1);
    const digits = rest.match(/^\d{0,2}/)?.[0] ?? "";
    rest = rest.slice(digits.length);
    const followedBySeparator = /^[.,/-]/.test(rest);
    // Pad a single digit only once the user has moved past it.
    const field =
      digits.length === 1 && followedBySeparator ? "0" + digits : digits;
    out += "-" + field;
    if (digits.length === 0) return out;
    if (field.length === 2 && part === 0 && rest === "" && !hadSeparator) {
      // "202612" -> "2026-12": wait for the day digits.
      return out;
    }
  }
  return out;
}

/** True for a complete, real calendar date in YYYY-MM-DD. */
export function isValidIsoDate(value: string): boolean {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(value)) return false;
  const [y, m, d] = value.split("-").map(Number);
  const date = new Date(Date.UTC(y, m - 1, d));
  return (
    date.getUTCFullYear() === y &&
    date.getUTCMonth() === m - 1 &&
    date.getUTCDate() === d
  );
}

/**
 * Final tidy-up when the field loses focus: zero-pad a single-digit month or
 * day ("2026-1-5" -> "2026-01-05"). Leaves anything else unchanged.
 */
export function finalizeDateInput(value: string): string {
  const m = value.match(/^(\d{4})-(\d{1,2})-(\d{1,2})$/);
  if (!m) return value;
  return `${m[1]}-${m[2].padStart(2, "0")}-${m[3].padStart(2, "0")}`;
}
