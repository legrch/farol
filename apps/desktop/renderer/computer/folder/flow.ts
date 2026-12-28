// The one folder change of a window. It outlives the page that started it.
import type { Intent } from "../../contract/intent";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { GuidedWorkspaceAccess } from "./access";

export type FolderFlow = {
  access: GuidedWorkspaceAccess;
  busy: boolean;
  // Of a flow under way that means to have the connection back: whether it still
  // does. The settings may name no runtime then, and he may disconnect all the
  // same.
  resumes?: (() => boolean) | undefined;
  // A folder check stopped the connection and did not put it back.
  stopped?: boolean;
  // The refused start of the Connect beside that word.
  connectRefused?: Intent | null;
  // A flow outlives the page that started it, and the window's snapshot need
  // not change when it ends: a page hears of these fields here.
  subscribe(listener: () => void): () => void;
  revision(): number;
  changed(): void;
};
export const folderSetupByWindow = new WeakMap<RendererFacade, FolderFlow>();

export function connected(snapshot: WindowSnapshot): boolean {
  const configuration = snapshot.configuration;
  return (
    configuration?.status === "ready" &&
    configuration.settings.connectors.secureMcp.runtime !== null
  );
}

export function folderSetup(facade: RendererFacade): FolderFlow {
  const known = folderSetupByWindow.get(facade);
  if (known) return known;
  let revision = 0;
  const listeners = new Set<() => void>();
  const made: FolderFlow = {
    access: new GuidedWorkspaceAccess(),
    busy: false,
    subscribe(listener) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    revision: () => revision,
    changed() {
      revision++;
      listeners.forEach((listener) => listener());
    },
  };
  // Once the connection is back, a later stop is not the folder check's. The
  // window hears of it whichever page is open.
  facade.subscribe(() => {
    if (!made.busy && connected(facade.getSnapshot())) made.stopped = false;
  });
  folderSetupByWindow.set(facade, made);
  return made;
}

/** Whether a folder flow of this window owes the connection it stopped. */
export function flowResumes(facade: RendererFacade): boolean {
  const flow = folderSetupByWindow.get(facade);
  return flow?.busy === true && flow.resumes?.() === true;
}

/** Marks a change as under way or ended, and tells the pages. */
export function hold(
  flow: FolderFlow,
  busy: boolean,
  resumes?: () => boolean,
): void {
  flow.busy = busy;
  flow.resumes = resumes;
  flow.changed();
}

export function stillOwed(flow: FolderFlow, snapshot: WindowSnapshot): boolean {
  return flow.stopped === true && !connected(snapshot);
}

// The flow restarts only what it stopped itself in the same run, after a
// check that passed: a connection still down after it stays owed.
export function noteStopped(
  flow: FolderFlow,
  snapshot: WindowSnapshot,
  wasRunning: boolean,
): void {
  flow.stopped = wasRunning && !connected(snapshot);
  flow.connectRefused = null;
}
