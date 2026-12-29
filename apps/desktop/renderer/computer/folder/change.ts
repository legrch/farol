// What every folder operation needs of its window, and the part they share.
import type { ProductConfigurationCommand } from "../../../ipc/configuration/contract";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import type { ActionDispatch } from "../../command/dispatch/actions";
import type { FolderFlow } from "./flow";

export type FolderPort = Readonly<{
  flow: FolderFlow;
  snapshot(): WindowSnapshot;
  run(command: ProductConfigurationCommand): Promise<Intent | null>;
  runClassified(command: ProductConfigurationCommand): Promise<ActionDispatch>;
}>;
