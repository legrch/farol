/**
 * The authority an assignment was composed under.
 *
 * A draft that survives a background event must not become a way to run
 * against a grant that has since changed. This is compared at submit, not at
 * restore: restoring text is not restoring permission.
 */
export type AgentAuthority = Readonly<{
  workspaceId: string;
  configGeneration: number;
  hostExecutablePath: string | null;
}>;

export const AGENT_AUTHORITY_CHANGED =
  "The approved workspace or host changed while this assignment was being written. Check the scope and run it again.";

export function agentAuthorityUnchanged(
  composedUnder: AgentAuthority | null,
  now: AgentAuthority | null,
): boolean {
  if (composedUnder === null || now === null) return false;
  return (
    composedUnder.workspaceId === now.workspaceId &&
    composedUnder.configGeneration === now.configGeneration &&
    composedUnder.hostExecutablePath === now.hostExecutablePath
  );
}
