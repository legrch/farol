import type { ProductConfigurationCommand } from "../../../../../src/pkg/product-settings/contract";
import { onboardingFacts } from "../../../../../src/ui/onboarding";
import { beginChange, type FolderChange, type FolderPort } from "./change";
import { connected, hold, noteStopped, stillOwed } from "./flow";
import { commandsReady } from "./model";

/** What the owner changes of a folder; nothing where it is only checked. */
export type FolderPlan = Readonly<{
  access?: "read" | "write";
  commands?: "none" | "workspace";
  filePolicy?: "approved-roots-v1";
  gitHistoryApproved?: boolean;
}>;

/** The change that a check goes on from, and the connection it began with. */
export type Continued = Readonly<{
  change: FolderChange;
  connectWhenConfigured: boolean;
  previousRuntimeGeneration: string | undefined;
}>;

/** Changes a folder's access as planned and checks it. */
export async function updateFolder(
  port: FolderPort,
  workspaceId: string,
  plan: FolderPlan = {},
  continued?: Continued,
): Promise<void> {
  const { flow } = port;
  const change = continued?.change ?? beginChange(port);
  const connectWhenConfigured = continued?.connectWhenConfigured ?? false;
  const previousRuntimeGeneration = continued?.previousRuntimeGeneration;
  // The flow holds over what is uncertain and over a Stop it could not
  // confirm. Taking access away is sent all the same: Go judges it.
  const reduction: ProductConfigurationCommand | null =
    plan.access === "read"
      ? { kind: "computer.update-access", workspaceId, access: "read" }
      : plan.commands === "none"
        ? { kind: "computer.update-commands", commands: "none" }
        : null;
  if (flow.busy || (!reduction && flow.access.requiresReadback())) return;
  let asked = false;
  const wasRunning =
    stillOwed(flow, port.snapshot()) ||
    connectWhenConfigured ||
    connected(port.snapshot());
  hold(flow, true, wasRunning ? change.resumes : undefined);
  const current = port.snapshot();
  try {
    const computer =
      current.configuration?.status === "ready"
        ? current.configuration.settings.computer
        : null;
    await flow.access.run(
      {
        ...change.access,
        run: (command) => {
          asked ||= command.kind === reduction?.kind;
          return change.access.run(command);
        },
      },
      {
        workspaceId,
        includeGitWithCommands: true,
        ...(plan.commands === undefined && computer && commandsReady(computer)
          ? { commands: "workspace" as const }
          : {}),
        ...plan,
        connectWhenConfigured,
        ...(previousRuntimeGeneration ? { previousRuntimeGeneration } : {}),
      },
      onboardingFacts(
        current.configuration?.status === "ready"
          ? current.configuration.settings
          : null,
        current.buildId ?? "",
      ),
    );
    if (reduction && !asked) await port.run(reduction);
    noteStopped(flow, port.snapshot(), wasRunning && !change.disconnected());
  } finally {
    hold(flow, false);
  }
}
