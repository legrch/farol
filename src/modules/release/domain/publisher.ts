// The publisher that this build trusts: SIGNING_TEAM_ID of
// tooling/signing-policy.mjs, and the same as in Go
// (apps/engine/modules/release/domain/publisher). While it is empty the build is
// unsigned and no signed record or release is confirmed.
export const PINNED_TEAM: string = "";

/** Whether a record names the pinned team. Who may follow whom is Go's rule. */
export function trustsTeam(teamId: unknown, team: string): boolean {
  return /^[A-Z0-9]{10}$/u.test(team) && teamId === team;
}
