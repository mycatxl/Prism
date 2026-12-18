import type { AdminPlan, PlanPatch, PlanWrite } from "./types";

/** Only send edited fields so a stale editor cannot undo another operator's stop or hide. */
export function changedPlanFields(original: AdminPlan, updated: PlanWrite, applyToExisting: boolean): PlanPatch {
  const patch = Object.fromEntries(Object.entries(updated).filter(([field, value]) =>
    JSON.stringify(original[field as keyof PlanWrite]) !== JSON.stringify(value),
  )) as PlanPatch;
  if (applyToExisting) patch.apply_to_existing = true;
  return patch;
}
