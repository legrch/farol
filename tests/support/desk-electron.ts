// What a desktop without Electron has of it, one for each run of the app: the
// run that asks is the one whose work asks.
import { AsyncLocalStorage } from "node:async_hooks";

import type {
  InstalledUpdateRuntimeOptions,
  UpdateCore,
} from "../../apps/desktop/update/runtime";
import type { EngineLink } from "./engine-link";

type QuitEvent = Readonly<{ preventDefault: () => void }>;

export type FakeApp = ReturnType<typeof fakeApp>;

export function fakeApp(paths: Readonly<Record<string, string>>) {
  const quits: ((event: QuitEvent) => void)[] = [];
  let ended!: () => void;
  const exited = new Promise<void>((resolve) => (ended = resolve));
  const app = {
    on: (event: string, listener: (event: QuitEvent) => void) => {
      if (event === "before-quit") quits.push(listener);
    },
    prependListener: (event: string, listener: (event: QuitEvent) => void) => {
      if (event === "before-quit") quits.unshift(listener);
    },
    once: () => undefined,
    removeListener: () => undefined,
    quit: () => {
      for (const listener of quits)
        listener({ preventDefault: () => undefined });
    },
    exit: () => ended(),
    whenReady: async () => undefined,
    hasSingleInstanceLock: () => true,
    getPath: (name: string) => {
      const found = paths[name];
      if (found === undefined) throw new Error(`no path ${name}`);
      return found;
    },
  };
  return { app, exited };
}

export type Running = Readonly<{
  app: FakeApp["app"];
  link: EngineLink;
  /**
   * What the installed updater was lent: the admission of one update, and the
   * way into each engine that replaced a lost one.
   */
  updates: {
    options: InstalledUpdateRuntimeOptions | null;
    cores: UpdateCore[];
  };
}>;

export const running = new AsyncLocalStorage<Running>();

const store = { flushStorageData: () => {}, cookies: { flushStore() {} } };

export const electron = {
  app: new Proxy({} as FakeApp["app"], {
    get: (_, name) =>
      running.getStore()!.app[name as keyof FakeApp["app"]] ?? undefined,
  }),
  screen: { on: () => undefined },
  session: { defaultSession: store, fromPartition: () => store },
  powerMonitor: { on: () => undefined, removeListener: () => undefined },
  BrowserWindow: class {
    static getFocusedWindow = () => null;
  },
  dialog: {},
  shell: {},
};

/** The updater of the app, which here has nothing to install. */
export async function idleUpdater(options: InstalledUpdateRuntimeOptions) {
  const { updates } = running.getStore()!;
  updates.options = options;
  const none = async () => undefined;
  return {
    snapshot: () => ({ phase: "unavailable", code: "UPDATE_NOT_INSTALLED" }),
    initialize: none,
    scheduledCheck: none,
    close: none,
    applyOnNormalQuit: async () => ({
      status: "skipped",
      code: "UPDATE_QUIT_OWNER_UNAVAILABLE",
    }),
    successor: (core: UpdateCore) => {
      updates.cores.push(core);
      return null;
    },
  };
}
