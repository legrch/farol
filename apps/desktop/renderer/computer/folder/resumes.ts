import { useSyncExternalStore } from "react";
import type { RendererFacade } from "../../../../../src/ui/renderer/contract";
import { flowResumes, folderSetup } from "./flow";

/** Whether a folder flow owes the connection, for a page which shows it. */
export function useFlowResumes(facade: RendererFacade): boolean {
  const flow = folderSetup(facade);
  useSyncExternalStore(flow.subscribe, flow.revision);
  return flowResumes(facade);
}
