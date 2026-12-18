import assert from "node:assert/strict";
import test from "node:test";
import {
  BITS_PER_MBPS,
  BYTES_PER_GB,
  exactUnitsText,
  unitsToBase,
} from "../src/features/admin/plan-units.ts";
import { MAX_DURATION_DAYS, parseIntegerInput } from "../src/lib/numbers.ts";
import { changedPlanFields } from "../src/features/admin/plan-write.ts";

/*
 * The plan form keeps the stored byte/bit count and only shows it as GB/Mbps, so
 * that editing one field cannot rewrite another. "Load → save" therefore has to
 * be the identity, for every quota, including the fractional ones an operator
 * actually types.
 *
 * `1.5 GiB` is the case an audit found: `Math.round(1.5 GiB / 1 GiB)` rendered as
 * "2", and saving a name change multiplied that back into 2 GiB.
 */

const QUOTAS = [
  1.5 * BYTES_PER_GB,
  0.25 * BYTES_PER_GB,
  1 * BYTES_PER_GB,
  2 * BYTES_PER_GB,
  100 * BYTES_PER_GB,
  1500 * BYTES_PER_GB,
  BYTES_PER_GB + 1,
  123456789,
  0,
];

test("a quota survives load → display → save unchanged", () => {
  for (const bytes of QUOTAS) {
    const shown = exactUnitsText(bytes, BYTES_PER_GB);
    assert.equal(
      unitsToBase(shown, BYTES_PER_GB),
      bytes,
      `${bytes} bytes rendered as "${shown}" and came back as ${unitsToBase(shown, BYTES_PER_GB)}`,
    );
  }
});

test("1.5 GiB is shown as 1.5, not 2", () => {
  const text = exactUnitsText(1.5 * BYTES_PER_GB, BYTES_PER_GB);
  assert.equal(text, "1.5");
  assert.equal(unitsToBase(text, BYTES_PER_GB), 1610612736);
  assert.equal(unitsToBase(text, BYTES_PER_GB) / BYTES_PER_GB, 1.5);
});

test("bandwidth survives the same round trip", () => {
  for (const bps of [1.5 * BITS_PER_MBPS, 100 * BITS_PER_MBPS, 10_000_000, 0]) {
    const shown = exactUnitsText(bps, BITS_PER_MBPS);
    assert.equal(unitsToBase(shown, BITS_PER_MBPS), bps, `${bps} bps rendered as "${shown}"`);
  }
  assert.equal(exactUnitsText(1.5 * BITS_PER_MBPS, BITS_PER_MBPS), "1.5");
});

test("invalid or unrepresentable quota input cannot silently remove a limit", () => {
  for (const text of ["", "   ", "abc", "-5", "0x10", "Infinity", "1e1000", "1e-1000", "0.00000000001"]) {
    assert.equal(unitsToBase(text, BYTES_PER_GB), null, `"${text}"`);
  }
  assert.equal(unitsToBase("0", BYTES_PER_GB), 0);
  assert.equal(exactUnitsText(0, BYTES_PER_GB), "0");
  assert.equal(exactUnitsText(Number.NaN, BYTES_PER_GB), "0");
});

test("integer form input preserves exponent values and refuses rounding or defaults", () => {
  for (const text of ["", "-1", "1.5", "0x10", "1e1000", "1e-1000", "1.00000000000000001", "36501", "9007199254740993"]) {
    assert.equal(parseIntegerInput(text, 1, MAX_DURATION_DAYS), null, text);
  }
  assert.equal(parseIntegerInput("1e2", 1, MAX_DURATION_DAYS), 100);
  assert.equal(parseIntegerInput("1000e-3", 1, MAX_DURATION_DAYS), 1);
  assert.equal(parseIntegerInput("36500", 1, MAX_DURATION_DAYS), 36500);
  assert.equal(parseIntegerInput("0"), 0);
  assert.equal(parseIntegerInput("0", 1, MAX_DURATION_DAYS), null);
});

test("an unrelated plan edit omits visibility and availability from PATCH", () => {
  const write = {
    name: "Original", platforms: [], ip_tiers: [], traffic_bytes: 1610612736,
    period: "month", max_concurrent: 5, max_rps: 10, max_bandwidth_bps: 1500000,
    max_keys: 2, duration_days: 30, price_micro: 2500001, is_hidden: false, status: "active",
  };
  const original = { ...write, id: "private-offer", active_user_count: 1, created_at_ns: 1, updated_at_ns: 1 };
  assert.deepEqual(changedPlanFields(original, { ...write, name: "Renamed" }, false), { name: "Renamed" });
  assert.deepEqual(changedPlanFields(original, { ...write, is_hidden: true }, false), { is_hidden: true });
  assert.deepEqual(changedPlanFields(original, write, true), { apply_to_existing: true });
});
