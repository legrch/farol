// What every folder operation needs of its window, and the part they share.
import type { ProductConfigurationCommand } from "../../../ipc/configuration/contract";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import type { ActionDispatch } from "../../command/dispatch/actions";
import type { FolderFlow } from "./flow";
import { connectionIdentity } from "../../../ipc/computer/onboarding";

export type FolderPort = Readonly<{
  flow: FolderFlow;
  readonly rendered?: WindowSnapshot;
  snapshot(): WindowSnapshot;
  refresh(): Promise<void>;
  run(command: ProductConfigurationCommand): Promise<Intent | null>;
  runClassified(command: ProductConfigurationCommand): Promise<ActionDispatch>;
}>;

/** Match only the settings involved in a folder change. A different setup
 * step can advance the document revision while the picker is open. */
export function sameScope(
  rendered: WindowSnapshot,
  current: WindowSnapshot,
  change?: {
    /** Approved: the folder was picked again, which only ends a connection. */
    kind: "addition" | "removal" | "approved";
    workspaceId: string;
  },
): boolean {
  if (
    rendered.status !== "current" ||
    current.status !== "current" ||
    !rendered.buildId ||
    rendered.buildId !== current.buildId ||
    rendered.destination !== current.destination ||
    rendered.configuration?.status !== "ready" ||
    current.configuration?.status !== "ready" ||
    !rendered.configuration.assessment ||
    !current.configuration.assessment
  )
    return false;
  const before = rendered.configuration.settings;
  const after = current.configuration.settings;
  const runtime = after.connectors.secureMcp.runtime;
  if (
    connectionIdentity(rendered.configuration) !==
      connectionIdentity(current.configuration) ||
    ((!change || runtime) &&
      runtime?.runtimeGeneration !==
        before.connectors.secureMcp.runtime?.runtimeGeneration)
  )
    return false;

  const expected = { ...before.computer };
  if (change && change.kind !== "approved") {
    expected.generation++;
    const retained = expected.workspaces.filter(
      (item) => item.workspaceId !== change.workspaceId,
    );
    if (change.kind === "removal") {
      if (retained.length !== expected.workspaces.length - 1) return false;
      expected.workspaces = retained;
    } else {
      const added = after.computer.workspaces.at(-1);
      if (
        retained.length !== expected.workspaces.length ||
        added?.workspaceId !== change.workspaceId ||
        added.access !== "read" ||
        added.gitHistoryApproved
      )
        return false;
      expected.workspaces = [...retained, added];
    }
  }
  return JSON.stringify(after.computer) === JSON.stringify(expected);
}
