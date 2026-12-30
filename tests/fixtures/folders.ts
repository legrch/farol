import { published } from "./steps";
import type {
  ProductConfigurationCommand,
  ProductSettings,
} from "../../apps/desktop/ipc/configuration/contract";
import type { Intent } from "../../apps/desktop/renderer/contract/intent";
import type { RendererFacade } from "../../apps/desktop/renderer/contract/facade";
import type { WindowSnapshot } from "../../apps/desktop/renderer/contract/snapshot";
import type { FolderPort } from "../../apps/desktop/renderer/computer/folder/change";
import { folderSetup } from "../../apps/desktop/renderer/computer/folder/flow";
import { fixtureBuildId, guidedSettingsFixture } from "./guided-onboarding";

export const secondFolderId = "00000000-0000-4000-8000-000000000003";
export const pickId = "00000000-0000-4000-8000-000000000004";

type Reply =
  (Pick<Intent, "state" | "code"> & { leftStopped?: boolean }) | null;

// A window with synthetic settings that Go would answer as here. No native
// filesystem, connection or grant.
export function folderWindow(settings = guidedSettingsFixture()) {
  const listeners = new Set<() => void>();
  let snapshot = {
    status: "current",
    runtime: "ready",
    buildId: fixtureBuildId,
    destination: { area: "setup", setupStep: "folders" },
    evidence: null,
    intents: {},
    configuration: published(settings, fixtureBuildId),
  } as unknown as WindowSnapshot;
  const facade = {
    getSnapshot: () => snapshot,
    subscribe: (listener: () => void) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
  } as unknown as RendererFacade;
  const move = (over: Record<string, unknown>) => {
    snapshot = { ...snapshot, ...over } as WindowSnapshot;
    listeners.forEach((listener) => listener());
  };
  const saved = () =>
    (snapshot.configuration as { settings: ProductSettings }).settings;
  const save = (change: (next: ProductSettings) => void) => {
    const next = structuredClone(saved());
    change(next);
    next.revision += 1;
    move({ configuration: published(next, fixtureBuildId) });
  };
  const evidence = (value: Record<string, unknown>) =>
    move({ evidence: { revision: saved().revision, value } });

  const disconnect = (next: ProductSettings) => {
    next.connectors.secureMcp.runtime = null;
  };

  function apply(command: ProductConfigurationCommand): void {
    switch (command.kind) {
      case "connector.stop":
        return save(disconnect);
      case "connector.start":
        return save((next) => {
          next.connectors.secureMcp.runtime = {
            state: "ready",
            computerGeneration: next.computer.generation,
            connectorGeneration: 1,
            runtimeGeneration: "f".repeat(64),
            buildId: fixtureBuildId,
            observedAt: "2026-01-01T00:00:00.000Z",
          };
        });
      case "computer.choose-workspace":
        return evidence({
          kind: "computer.workspace-pick",
          selectionId: pickId,
        });
      case "computer.add-workspace":
        // Another set of folders stops a live connection by itself.
        save((next) => {
          disconnect(next);
          next.computer.generation += 1;
          next.computer.workspaces.push({
            ...structuredClone(next.computer.workspaces[0]!),
            workspaceId: secondFolderId,
            root: "/tmp/second",
          });
        });
        return evidence({
          kind: "computer.workspace-selection",
          revision: saved().revision,
          workspaceId: secondFolderId,
        });
      case "computer.remove-workspace":
        return save((next) => {
          disconnect(next);
          next.computer.generation += 1;
          next.computer.workspaces = next.computer.workspaces.filter(
            (item) => item.workspaceId !== command.workspaceId,
          );
        });
      case "computer.guide-folder":
        return apply({ kind: "connector.start" });
    }
  }

  const commands: ProductConfigurationCommand[] = [];
  const sent: ProductConfigurationCommand["kind"][] = [];
  // What answers a command instead of Go; it may move the window first.
  const answers: Partial<
    Record<ProductConfigurationCommand["kind"], () => Reply>
  > = {};
  const send = (command: ProductConfigurationCommand): Intent | null => {
    sent.push(command.kind);
    commands.push(command);
    const answer = answers[command.kind];
    if (!answer) apply(command);
    const reply = answer ? answer() : { state: "applied" as const, code: null };
    if (!reply) return null;
    const intent = { id: `settings:${command.kind}:`, ...reply };
    const selection = snapshot.evidence;
    if (
      command.kind === "computer.add-workspace" &&
      selection?.value.kind === "computer.workspace-selection"
    )
      return {
        ...intent,
        addedFolder: {
          workspaceId: selection.value.workspaceId,
          revision: selection.value.revision,
        },
      };
    if (command.kind !== "computer.guide-folder") return intent;
    return {
      ...intent,
      guide: {
        operationId: command.operationId,
        state: reply.state === "applied" ? "done" : "failed",
        reconnected: reply.state === "applied",
        leftStopped: "leftStopped" in reply && reply.leftStopped === true,
      },
    };
  };
  const flow = folderSetup(facade);
  const port: FolderPort = {
    flow,
    snapshot: () => snapshot,
    refresh: async () => undefined,
    run: async (command) => send(command),
    runClassified: async (command) => ({
      state: "attempted",
      result: send(command),
    }),
  };
  return {
    port,
    flow,
    facade,
    commands,
    sent,
    answers,
    apply,
    move,
    save,
    saved,
  };
}
