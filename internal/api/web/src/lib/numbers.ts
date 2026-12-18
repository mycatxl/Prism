export const MAX_DURATION_DAYS = 36_500;

/** Parse browser decimal/exponent input without truncation or silent defaults. */
export function parseIntegerInput(text: string, min = 0, max = Number.MAX_SAFE_INTEGER): number | null {
  const raw = text.trim();
  if (raw.length > 128 || !/^(?:\d+(?:\.\d*)?|\.\d+)(?:e[+-]?\d+)?$/i.test(raw)) return null;
  const value = Number(raw);
  if (!Number.isSafeInteger(value) || value < min || value > max) return null;
  const [mantissa, exponent = "0"] = raw.toLowerCase().split("e");
  const [whole, fraction = ""] = mantissa.split(".");
  const digits = (whole + fraction).replace(/^0+/, "");
  if (!digits) return value;
  const shift = Number(exponent) - fraction.length;
  if (shift < 0 && (-shift >= digits.length || /[1-9]/.test(digits.slice(shift)))) return null;
  return value;
}
