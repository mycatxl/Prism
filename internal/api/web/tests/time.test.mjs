import assert from "node:assert/strict";
import test from "node:test";
import { getCurrentLocale, setCurrentLocale } from "../src/i18n/locale.ts";
import { formatNanosecondDateTime } from "../src/lib/time.ts";

test("nanosecond timestamps retain localized minute formatting and empty fallbacks", () => {
  const previousLocale = getCurrentLocale();
  const timestamp = Date.UTC(2024, 0, 15, 16, 17, 42, 123) * 1_000_000;
  const options = {
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  };

  try {
    for (const locale of ["en-US", "zh-CN"]) {
      setCurrentLocale(locale);
      const expected = new Intl.DateTimeFormat(locale, options).format(new Date(Math.round(timestamp / 1_000_000)));
      assert.equal(formatNanosecondDateTime(timestamp), expected);
    }

    for (const value of [undefined, null, 0, -1, Number.NaN, Number.POSITIVE_INFINITY]) {
      assert.equal(formatNanosecondDateTime(value), "-");
    }
  } finally {
    setCurrentLocale(previousLocale);
  }
});
