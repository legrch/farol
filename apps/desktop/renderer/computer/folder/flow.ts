// The one folder change of a window. It outlives the page that started it.
import type { Intent } from "../../contract/intent";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";

export type FolderFlow = {
  busy: boolean;
  picking?: boolean;
  /** A send was attempted and returned no receipt to this window. */
  unconfirmed?: boolean;
  awaiting?: Map<string, number>;
  /** Only one grant can be outstanding, even while withdrawals run. */
  unconfirmedCommands?: string;
  // Only an admitted guide can supersede an earlier connection receipt.
  submitted?: number;
  settled?: number;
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
    const current = facade.getSnapshot();
    if (!made.busy && connected(current)) made.stopped = false;
    observeGuides(made, current);
  });
  folderSetupByWindow.set(facade, made);
  return made;
}

/** A refresh can settle a lost reply on any page, even before the dispatcher
 * returns to the caller. Consume each matching receipt just once. */
export function observeGuides(flow: FolderFlow, current: WindowSnapshot): void {
  if (!flow.awaiting?.size) return;
  for (const intent of Object.values(current.intents)) {
    const id = intent.guideOperationId;
    const guide = intent.guide;
    if (
      !id ||
      guide?.operationId !== id ||
      (!intent.savedValueRead && guide.step !== "stop")
    )
      continue;
    const order = flow.awaiting.get(id);
    if (order === undefined) continue;
    flow.awaiting.delete(id);
    if (flow.unconfirmedCommands === id) delete flow.unconfirmedCommands;
    flow.unconfirmed = flow.awaiting.size > 0;
    settleGuide(flow, current, order, guide);
    if (!flow.busy && !mayResume(flow)) flow.resumes = undefined;
    flow.changed();
  }
}

/** Disconnect ends the promise to resume even if the answer is still in flight. */
export function disconnectFolders(flow: FolderFlow): void {
  flow.settled = flow.submitted ?? 0;
  flow.resumes = undefined;
  flow.stopped = false;
  flow.connectRefused = null;
  flow.changed();
}

function mayResume(flow: FolderFlow): boolean {
  return Array.from(flow.awaiting?.values() ?? []).some(
    (order) => order > (flow.settled ?? 0),
  );
}

export function settleGuide(
  flow: FolderFlow,
  snapshot: WindowSnapshot,
  order: number,
  guide: NonNullable<Intent["guide"]>,
): void {
  if (
    order <= (flow.settled ?? 0) ||
    guide.state === "busy" ||
    (guide.state === "refused" && !guide.leftStopped) ||
    (guide.state === "changed" && !guide.leftStopped)
  )
    return;
  flow.settled = order;
  noteStopped(flow, snapshot, guide.leftStopped);
}

/** Whether a folder flow of this window owes the connection it stopped. */
export function flowResumes(facade: RendererFacade): boolean {
  const flow = folderSetupByWindow.get(facade);
  return flow?.resumes?.() === true;
}

/** Marks a change as under way or ended, and tells the pages. */
export function hold(
  flow: FolderFlow,
  busy: boolean,
  resumes?: () => boolean,
): void {
  flow.busy = busy;
  if (busy || !mayResume(flow)) flow.resumes = resumes;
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
  leftStopped: boolean,
): void {
  flow.stopped = leftStopped && !connected(snapshot);
  flow.connectRefused = null;
}
