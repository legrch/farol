// What every folder operation needs of its window, and the part they share.
import type { ProductConfigurationCommand } from "../../../../../src/pkg/product-settings/contract";
import { STOPPED_BY_OWNER } from "../../../../../src/ui/renderer/cancel";
import { STOP_INTENT } from "../../../../../src/ui/renderer/command-eligibility";
import type {
  Intent,
  WindowSnapshot,
} from "../../../../../src/ui/renderer/contract";
import type { WorkspaceAccessPort } from "../../../../../src/ui/workspace";
import type { ActionDispatch } from "../../page";
import type { FolderFlow } from "./flow";

export type FolderPort = Readonly<{
  flow: FolderFlow;
  snapshot(): WindowSnapshot;
  run(command: ProductConfigurationCommand): Promise<Intent | null>;
  runClassified(command: ProductConfigurationCommand): Promise<ActionDispatch>;
}>;

export type FolderChange = Readonly<{
  /** Whether the change still means to have the connection back. */
  resumes(): boolean;
  /** Whether the owner disconnected this Mac himself since it began. */
  disconnected(): boolean;
  /** What the guided check of a folder's access sends through. */
  access: WorkspaceAccessPort;
}>;

// One folder change: what its flow sends, and whether the owner disconnected
// this Mac himself. The page then says nothing of a connection left stopped.
export function beginChange(port: FolderPort): FolderChange {
  const stop = () => port.snapshot().intents[STOP_INTENT];
  const before = stop();
  const his = () => (stop() === before ? undefined : stop()?.state);
  let refused = false;
  return {
    resumes: () => his() !== "applied",
    disconnected: () => refused || (his() ?? "refused") !== "refused",
    access: {
      settings: () => {
        const configuration = port.snapshot().configuration;
        return configuration?.status === "ready"
          ? configuration.settings
          : null;
      },
      buildId: () => port.snapshot().buildId ?? "",
      issueCheckId: () => crypto.randomUUID(),
      run: async (command) => {
        const outcome = await port.runClassified(command);
        // Only the local guards prove no dispatch. A null result after
        // entering the facade can hide an effect and must stay unknown.
        if (outcome.state === "not-sent") return "refused";
        const intent = outcome.result;
        refused ||= intent?.code === STOPPED_BY_OWNER;
        return intent?.state === "applied" || intent?.state === "refused"
          ? intent.state
          : "unknown";
      },
    },
  };
}
