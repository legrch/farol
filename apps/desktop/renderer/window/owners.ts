// The owners of the window, each made here once and given what it may ask of the
// others. An owner made later is only asked once the window runs.
import type { NavigationShortcuts } from "../../../../src/pkg/ipc/shortcuts";
import type { ProductConfigurationCommand } from "../../../../src/pkg/product-settings/contract";
import { ConfigurationRequestOrder } from "./order";
import { ConnectionStatusClock } from "../../../../src/ui/renderer/connection/clock";
import type { Appearance } from "../contract/snapshot";
import type { Destination } from "../contract/destination";
import type { PreloadApi } from "../contract/preload";
import type { RendererFacade } from "../contract/facade";
import type { WorkspaceReadbackBinding } from "../computer/folder/access";
import { createSignIn, type SignIn } from "../chat/session/observation";
import { createRecord } from "../computer/activity/record";
import { withoutForeignRecovery } from "../computer/connection/recovery";
import { createEditRegistry } from "../computer/folder/edits";
import { createBrowser, type Browser } from "../navigation/browser";
import { createHost } from "../navigation/host";
import {
  closedOverStoppedEngine,
  createLayout,
  type Layout,
} from "../navigation/layout";
import { createVisits, movesLayout, type Visits } from "../navigation/visits";
import { createCompletion } from "../pages/setup/completion";
import { createUpdateView } from "../release/update/adopt";
import { createUpdateIntents } from "../release/update/intents";
import { BootstrapProjectionSchema, initial } from "../snapshot";
import { createBoot, type Boot } from "./boot";
import { createConfigure } from "./configure";
import { createDispatch } from "./dispatch";
import { createKinds } from "./kinds";
import { createPreferences } from "./preferences";
import { createReadback } from "./readback";
import { createSession } from "./session";
import { afterSettled } from "./settled";
import { createStore } from "./store";
import { createWrites } from "./writes";

export type OwnerPorts = Readonly<{
  api: PreloadApi;
  /** The window itself: what an owner asks of it goes where the views' does. */
  facade: Pick<
    RendererFacade,
    "configure" | "navigate" | "refresh" | "returnToSetup"
  >;
  keepAppearance: (value: Appearance) => void;
  keepShortcuts: (value: NavigationShortcuts) => void;
  compact: () => boolean;
}>;

export function createOwners(ports: OwnerPorts) {
  const { api, facade, compact, keepAppearance, keepShortcuts } = ports;
  const store = createStore(initial, {
    consequences: [
      (state, change) => visits.leaveGoneChat(state, change),
      withoutForeignRecovery,
      closedOverStoppedEngine,
      (state, change) => signin.endReads(state, change),
    ],
    published: (change) => {
      if (movesLayout(change)) layout.present();
    },
  });
  const { snapshot, patch, disposed } = store;
  const order = new ConfigurationRequestOrder();
  // What each folder check was asked of, until a read has confirmed it.
  const checks = new Map<string, WorkspaceReadbackBinding>();
  // Window-local provenance and permanent consumption, never backend authority.
  const edits = createEditRegistry(store);
  const refresh = () => facade.refresh();
  /** What every owner is given: the bridge, the snapshot and its one patch. */
  const window = {
    ...{ api, snapshot, patch, disposed },
    booting: () => boot.booting(),
    configure: (command: ProductConfigurationCommand, intention: string) =>
      facade.configure(command, intention),
    navigate: (destination: Partial<Destination>) =>
      facade.navigate(destination),
    navigationRevision: () => visits.revision(),
  };
  const completeSetup = createCompletion(window);
  const dispatcher = createDispatch({
    ...window,
    settled: (key, result) =>
      afterSettled({ refresh, signin, completeSetup }, key, result),
  });
  const session = createSession({
    ...window,
    missed: () => boot.missed(),
    signin: {
      invalidate: () => signin.invalidate(),
      scheduleReads: () => signin.scheduleReads(),
    },
  });
  const connection = new ConnectionStatusClock({
    disposed,
    current: () => snapshot().connectionStatus,
    buildId: () => snapshot().buildId,
    environment: () => snapshot().environment,
    publish: (view) => patch({ connectionStatus: view }),
    readBootstrap: async () =>
      BootstrapProjectionSchema.safeParse(await api.bootstrap()).data ?? null,
  });
  const layout: Layout = createLayout({ ...window, compact });
  const update = createUpdateView({
    ...window,
    released: layout.presentHeld,
  });
  const updates = createUpdateIntents({
    ...window,
    dispatch: dispatcher.send,
    ...update,
  });
  const signin: SignIn = createSignIn({
    ...window,
    timers: {
      set: (run, ms) => setTimeout(run, ms),
      clear: (handle) => clearTimeout(handle),
      now: () => performance.now(),
    },
    lifecycle: window,
    effects: {
      returnToSetup: () => facade.returnToSetup(),
      completeSetup,
    },
  });
  const readback = createReadback({
    ...window,
    counters: {
      order,
      browserRoute: () => browser.routeRevision(),
      stale: session.staleRevision,
    },
    effects: {
      ...session,
      reconcileSignIn: signin.reconcile,
      connection: {
        begin: () => connection.beginRead(),
        adopt: (data, read) => connection.adoptRead(data, read),
      },
      workspaceCommand: (intention) => checks.get(intention),
      consumeWorkspaceCommand: (intention) => {
        checks.delete(intention);
        dispatcher.release(intention);
      },
    },
  });
  const tasksKnown = readback.tasksInitialized;
  const browser: Browser = createBrowser({
    ...window,
    send: dispatcher.send,
    signin,
  });
  const visits: Visits = createVisits({
    ...window,
    ...{ tasksKnown, layout, browser, signin },
  });
  const host = createHost({
    ...window,
    ...{ tasksKnown, visits, layout, signin, refresh },
    updatesOpened: () => updates.requestCheckOnOpen(window.booting()),
  });
  const preferences = createPreferences({
    ...window,
    ...{ keepAppearance, keepShortcuts },
    send: dispatcher.send,
  });
  const writes = createWrites({
    ...window,
    release: dispatcher.release,
    read: readback.refresh,
  });
  const configure = createConfigure({
    ...window,
    order,
    dispatch: dispatcher,
    adoptConfiguration: readback.adoptConfiguration,
    kinds: createKinds({
      ...window,
      ...{ signin, checks, edits },
      presentBrowser: browser.present,
    }),
  });
  const record = createRecord({
    ...window,
    buffer: readback.bufferEvent,
    missed: () => boot.missed(),
    stale: session.stale,
  });
  const boot: Boot = createBoot({
    ...window,
    ...{ order, readback, signin, layout, browser, visits, host, update },
    ...{ connection, session },
    settlePendingCheck: updates.settlePendingCheck,
    ...{ record, refresh },
  });
  return {
    ...{ store, window, connection, dispatcher, session, layout, signin },
    ...{ readback, browser, visits, host, updates, preferences, writes },
    ...{ configure, boot },
  };
}
