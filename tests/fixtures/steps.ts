import type {
  ProductSettings,
  ProductConfigurationSnapshot,
} from "../../apps/desktop/ipc/configuration/contract";

export const buildId = "3".repeat(64);

// Mirror access.Describe for the saved workspaces in a window fixture.
function folderSet(computer?: Partial<ProductSettings["computer"]>) {
  const workspaces = computer?.workspaces ?? [];
  const identified = workspaces.filter((workspace) => workspace.rootIdentity);
  return {
    identified: identified.length,
    exclusions: identified.reduce(
      (count, workspace) => count + workspace.excludedPaths.length,
      0,
    ),
    folderLimit: 32,
    exclusionLimit: 32,
    addLimit: 32,
    commandChoices: workspaces.length
      ? ["none" as const, "workspace" as const, "full" as const]
      : ["none" as const],
    commandsReady:
      computer?.commands === "workspace" &&
      computer.filePolicy === "approved-roots-v1" &&
      workspaces.every((workspace) => workspace.gitHistoryApproved),
  };
}

// A scripted reply without any checks, including the partial documents
// used by the page action and cancel witnesses.
export function unchecked<T>(
  settings: T & { computer?: Partial<ProductSettings["computer"]> },
) {
  return {
    status: "ready" as const,
    settings,
    folderSet: folderSet(settings.computer),
    steps: {
      signin: false,
      folders: false,
      connection: false,
      attachment: false,
    },
  };
}

let sequence = 0;

// Script the engine's Assess reply for the records used by window tests.
export function published(
  settings: ProductSettings,
  currentBuild = buildId,
): Extract<ProductConfigurationSnapshot, { status: "ready" }> {
  const { computer, setup } = settings;
  const connector = settings.connectors.secureMcp;
  const { runtime, chatgptApp, confirmed } = connector;
  const verified = setup.computer.verified;
  const held =
    !currentBuild ||
    computer.pendingEdit ||
    setup.connect.outcomeUnknown ||
    runtime?.state === "outcome_unknown";
  const connection = Boolean(
    connector.tunnelClient &&
    connector.tunnelId &&
    connector.credential === "stored" &&
    runtime?.state === "ready" &&
    runtime.buildId === currentBuild &&
    runtime.computerGeneration === computer.generation &&
    runtime.connectorGeneration === connector.generation,
  );
  const matches = (record: typeof confirmed | typeof chatgptApp) =>
    record?.tunnelId === connector.tunnelId &&
    record?.connectorGeneration === connector.generation;
  const connectorUncertain = Boolean(
    setup.connect.outcomeUnknown || runtime?.state === "outcome_unknown",
  );
  const fenced = setup.connect.outcomeUnknown && !runtime;
  const account = Boolean(
    setup.chatgpt.verified && !setup.chatgpt.outcomeUnknown,
  );
  const current =
    !setup.computer.outcomeUnknown &&
    verified?.buildId === currentBuild &&
    verified.configRevision === computer.generation;
  const checked = ({
    rootIdentity,
    accessCheck,
    workspaceId,
  }: (typeof computer.workspaces)[number]) => {
    if (!rootIdentity || setup.computer.outcomeUnknown) return false;
    if (accessCheck === undefined)
      return (
        current &&
        workspaceId === verified.workspaceId &&
        setup.computer.reachable === "reachable"
      );
    return (
      accessCheck?.buildId === currentBuild &&
      accessCheck.computerGeneration === computer.generation &&
      accessCheck.rootIdentity.device === rootIdentity.device &&
      accessCheck.rootIdentity.inode === rootIdentity.inode
    );
  };
  const base =
    computer.workspaces.some(
      (folder) => folder.workspaceId === computer.pendingEdit?.workspaceId,
    ) ||
    setup.hosts.outcomeUnknown ||
    setup.verify.outcomeUnknown;
  const file = setup.computer.outcomeUnknown;
  const reply = {
    ...unchecked(settings),
    sequence: String(++sequence),
    engineGeneration: 1,
    assessment: {
      buildId: currentBuild,
      runtimeCurrent: connection,
      confirmed: matches(confirmed),
      ...(matches(chatgptApp) && { selectedApp: chatgptApp!.name }),
      connectorUncertain,
      ...(fenced && {
        recovery: {
          generation: String(connector.generation),
          revision: String(settings.revision),
        },
      }),
      folders: computer.workspaces.map((folder) => ({
        workspaceId: folder.workspaceId,
        checked: checked(folder),
        readCandidate:
          checked(folder) &&
          folder.access === "read" &&
          account &&
          folder.workspaceId === verified?.workspaceId &&
          verified.configRevision === computer.generation,
      })),
      taskReady:
        account &&
        setup.chatgpt.configured &&
        setup.chatgpt.reachable === "reachable",
      holds: {
        ordinary: base || file || connectorUncertain,
        recovering: base || file || (connectorUncertain && !fenced),
        checking: base || connectorUncertain,
        chat: setup.chatgpt.outcomeUnknown,
      },
    },
  };
  if (held) return reply;
  return {
    ...reply,
    steps: {
      signin:
        !setup.chatgpt.outcomeUnknown &&
        setup.chatgpt.verified?.buildId === currentBuild &&
        setup.chatgpt.reachable === "reachable",
      folders:
        current &&
        computer.workspaces.some(
          (folder) => folder.workspaceId === verified.workspaceId,
        ) &&
        computer.workspaces.every(checked),
      connection,
      attachment: connection && matches(chatgptApp) && matches(confirmed),
    },
  };
}
