// What the desktop without windows asks of Electron. Quit is Electron's: a
// before-quit listener may hold it, and nothing holding it ends the process.
import path from "node:path";

import { deskRoot } from "./root";

const root = deskRoot(__dirname);
const paths: Record<string, string> = {
  userData: path.join(
    root,
    "home/Library/Application Support/io.github.legrch.farol",
  ),
  home: path.join(root, "home"),
  temp: path.join(root, "t"),
};
type QuitEvent = Readonly<{ preventDefault(): void }>;
const quits: ((event: QuitEvent) => void)[] = [];
const nothing = () => undefined;

export const app = {
  on: (event: string, listener: (event: QuitEvent) => void) => {
    if (event === "before-quit") quits.push(listener);
  },
  prependListener: (event: string, listener: (event: QuitEvent) => void) => {
    if (event === "before-quit") quits.unshift(listener);
  },
  once: nothing,
  removeListener: nothing,
  quit: () => {
    let held = false;
    for (const listener of quits)
      listener({ preventDefault: () => void (held = true) });
    if (!held) setImmediate(() => process.exit(0));
  },
  exit: (code?: number) => process.exit(code ?? 0),
  relaunch: nothing,
  focus: nothing,
  whenReady: async () => undefined,
  hasSingleInstanceLock: () => true,
  getPath: (name: string) => {
    const found = paths[name];
    if (found === undefined) throw new Error(`no path ${name}`);
    return found;
  },
};
const store = { flushStorageData: nothing, cookies: { flushStore: nothing } };
export const screen = { on: nothing };
export const session = { defaultSession: store, fromPartition: () => store };
export const powerMonitor = { on: nothing, removeListener: nothing };
export class BrowserWindow {
  static getFocusedWindow = () => null;
  static getAllWindows = () => [];
}
export const dialog = {};
export const shell = {};
export const Menu = {};
export const Tray = class {};
export const nativeImage = {};
export const systemPreferences = {};
export const WebContentsView = class {};
export const contextBridge = {};
export const ipcRenderer = {};
export const ipcMain = { handle: nothing, on: nothing, removeHandler: nothing };
