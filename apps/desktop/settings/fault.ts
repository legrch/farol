export const WORKSPACE_EDIT_ACK_HOLD_ENV = "FAROL_E2E_HOLD_WORKSPACE_EDIT_ACK";

export const WORKSPACE_EDIT_ACK_HOLD_INVALID =
  "WORKSPACE_EDIT_E2E_ACK_HOLD_INVALID";

/**
 * Read one E2E budget under the lane's double gate.
 *
 * `null` means the lane is not armed — which is every production build, so
 * every caller's behaviour is the production one. A value that is set but is
 * not a count throws `invalidCode`, at the moment the budget is first needed
 * rather than at startup, so a setting for one seam never turns an unrelated
 * operation into a failure.
 */
export function e2eBudget(
  env: Readonly<Record<string, string | undefined>>,
  name: string,
  invalidCode: string,
): number | null {
  if (env.FAROL_E2E !== "1") return null;
  const raw = env[name];
  if (raw === undefined) return null;
  const budget = Number(raw);
  if (!Number.isSafeInteger(budget) || budget < 0) throw new Error(invalidCode);
  return budget;
}
