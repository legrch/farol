import { beforeEach, describe, expect, it, vi } from "vitest";
import { pathToFileURL } from "node:url";
import type {
  BrowserWindowConstructorOptions,
  HandlerDetails,
  WebContents,
  WebFrameMain,
} from "electron";
import {
  updatesChannels,
  type UpdatesProjection,
} from "../ipc/release/updates";

type Action = (...args: unknown[]) => void;
/** A window as this file fakes it: what the panel asks of one, and its options. */
type FakeWindow = BrowserWindow & {
  options: BrowserWindowConstructorOptions;
  destroyed: boolean;
};

const harness = vi.hoisted(() => ({
  windows: [] as unknown[],
  loadError: false,
  sendError: false,
}));
vi.mock("electron", () => {
  class Events {
    listeners = new Map<string, Action[]>();
    on(name: string, action: Action) {
      this.listeners.set(name, [...(this.listeners.get(name) ?? []), action]);
    }
    once(name: string, action: Action) {
      this.on(name, action);
    }
    emit(name: string, ...args: unknown[]) {
      for (const action of this.listeners.get(name) ?? []) action(...args);
    }
  }
  class Contents extends Events {
    mainFrame = { url: "" };
    isDestroyed = () => false;
    getURL = () => this.mainFrame.url;
    setWindowOpenHandler = vi.fn();
    send = vi.fn((channel: string, _value: unknown) => {
      if (harness.sendError && channel === updatesChannels.command)
        throw Error("lost send result");
    });
  }
  return {
    screen: {
      getDisplayMatching: () => ({
        workArea: { x: 100, y: 30, width: 1000, height: 800 },
      }),
    },
    BrowserWindow: class extends Events {
      destroyed = false;
      webContents = new Contents();
      setBounds = vi.fn();
      show = vi.fn();
      showInactive = vi.fn();
      hide = vi.fn();
      constructor(public options: BrowserWindowConstructorOptions) {
        super();
        harness.windows.push(this);
      }
      getBounds() {
        return { x: 100, y: 30, width: 900, height: 700 };
      }
      isDestroyed() {
        return this.destroyed;
      }
      close() {
        this.emit("close");
        this.destroy();
      }
      destroy() {
        this.destroyed = true;
        this.emit("closed");
      }
      async loadURL(url: string) {
        this.webContents.mainFrame.url = url;
        if (harness.loadError) throw Error("load failure");
      }
    },
  };
});
import { BrowserWindow } from "electron";
import fs from "node:fs";
import { DesktopUpdatesPanel, UPDATES_PANEL_SIZE } from "./updates";

const projection: UpdatesProjection = {
  update: { phase: "idle", checkedAt: null },
  installedVersion: "0.4.0",
  outcome: null,
  automaticEnabled: false,
  allowed: {
    check: true,
    download: false,
    skip: false,
    later: false,
    "restart-confirmed": false,
    automatic: true,
    recovery: true,
  },
};
const drawn = (index: number) => harness.windows[index] as FakeWindow;
/** Moves a window to another address, as a navigation would. */
const goTo = (window: BrowserWindow, url: string) =>
  Object.assign(window.webContents.mainFrame, { url });
const event = (window: BrowserWindow) => ({
  sender: window.webContents as WebContents,
  senderFrame: window.webContents.mainFrame as WebFrameMain,
});
beforeEach(() => {
  harness.windows = [];
  harness.loadError = false;
  harness.sendError = false;
});
async function fixture(
  mode: "default" | "hidden" | "secondary-visible" = "hidden",
  hostCanTransfer: () => boolean = () => true,
) {
  const owner = new BrowserWindow({});
  await owner.loadURL(pathToFileURL("/app/shell.html").href);
  const panel = new DesktopUpdatesPanel(hostCanTransfer);
  panel.bindOwner(owner, "/app");
  panel.publish(event(owner), projection);
  let admitted = true;
  const options = {
    owner,
    directory: "/app",
    mode,
    place: () => ({ x: -1200, y: 50, width: 480, height: 560 }),
    admitted: () => admitted,
  };
  await panel.open(options);
  return {
    owner,
    panel,
    options,
    window: drawn(1),
    admission: (value: boolean) => {
      admitted = value;
    },
  };
}

describe("Updates panel native fixture (no Electron process or installed updater)", () => {
  it("uses only existing attested assets, is nonmodal and coalesces opens", async () => {
    const f = await fixture("secondary-visible");
    await f.panel.open(f.options);
    expect(harness.windows).toHaveLength(2);
    expect(f.window.options).toMatchObject({
      modal: false,
      parent: f.owner,
      x: -1200,
      webPreferences: {
        sandbox: true,
        nodeIntegration: false,
        contextIsolation: true,
        preload: "/app/preload.cjs",
        additionalArguments: ["--farol-updates"],
      },
    });
    expect(f.window.webContents.getURL()).toBe(
      "file:///app/shell.html#farol-updates",
    );
    expect(f.window.showInactive).toHaveBeenCalledTimes(2);
    expect(f.window.show).not.toHaveBeenCalled();
    expect(f.owner.webContents.send).not.toHaveBeenCalled();
  });
  it.each(["sender", "subframe", "url"])(
    "denies a spoofed %s for state, intent and projection",
    async (fault) => {
      const f = await fixture();
      const forged = event(f.window);
      if (fault === "sender") forged.sender = f.owner.webContents;
      if (fault === "subframe")
        forged.senderFrame = {
          url: f.window.webContents.getURL(),
        } as WebFrameMain;
      if (fault === "url")
        goTo(f.window, `${f.window.webContents.mainFrame.url}-other`);
      expect(f.panel.isPanel(forged)).toBe(false);
      f.panel.relay(forged, { kind: "check" });
      f.panel.publish(forged, { ...projection, outcome: "unknown" });
      expect(f.owner.webContents.send).not.toHaveBeenCalled();
      expect(f.panel.state()).toMatchObject({ projection: { outcome: null } });
    },
  );
  it("rejects panel projection/settlement and shell effect relay", async () => {
    const f = await fixture();
    f.panel.publish(event(f.window), { ...projection, outcome: "unknown" });
    f.panel.relay(event(f.owner), { kind: "check" });
    f.panel.relay(event(f.window), { kind: "check", arbitrary: true });
    expect(f.owner.webContents.send).not.toHaveBeenCalled();
    f.panel.relay(event(f.window), { kind: "check" });
    f.panel.settle(event(f.window), { sequence: 1 });
    f.panel.settle(event(f.owner), { sequence: 2 });
    expect(f.panel.state()).toMatchObject({ pending: true });
  });
  it.each(["sender", "subframe", "url"])(
    "denies an owner %s spoof without clearing the relay",
    async (fault) => {
      const f = await fixture();
      f.panel.relay(event(f.window), { kind: "check" });
      const forged = event(f.owner);
      if (fault === "sender") forged.sender = f.window.webContents;
      if (fault === "subframe")
        forged.senderFrame = {
          url: f.owner.webContents.getURL(),
        } as WebFrameMain;
      if (fault === "url")
        goTo(f.owner, `${f.owner.webContents.mainFrame.url}-other`);
      expect(f.panel.isOwner(forged)).toBe(false);
      f.panel.publish(forged, { ...projection, outcome: "unknown" });
      f.panel.settle(forged, { sequence: 1 });
      if (fault === "url") goTo(f.owner, "file:///app/shell.html");
      expect(f.panel.state()).toMatchObject({
        pending: true,
        projection: { outcome: null },
      });
    },
  );
  it("retains the original relay across close/reopen and observation publications", async () => {
    const f = await fixture();
    f.panel.relay(event(f.window), { kind: "check" });
    f.window.close();
    await f.panel.open(f.options);
    const reopened = drawn(2);
    f.panel.publish(event(f.owner), projection);
    f.panel.relay(event(reopened), { kind: "check" });
    expect(f.owner.webContents.send).toHaveBeenCalledExactlyOnceWith(
      updatesChannels.command,
      { sequence: 1, intent: { kind: "check" } },
    );
    expect(f.panel.state()).toMatchObject({ pending: true });
    f.panel.settle(event(f.owner), { sequence: 1 });
    expect(f.panel.state()).toMatchObject({ pending: false });
  });
  it("does not retry after an ambiguous send, even after reopening", async () => {
    const f = await fixture();
    harness.sendError = true;
    f.panel.relay(event(f.window), { kind: "check" });
    f.window.close();
    await f.panel.open(f.options);
    f.panel.relay(event(drawn(2)), { kind: "check" });
    expect(f.panel.state()).toMatchObject({ pending: true });
    expect(f.owner.webContents.send).toHaveBeenCalledTimes(1);
  });
  it("rebinds after an ordinary close with no unconfirmed update command", async () => {
    const f = await fixture();
    f.window.close();
    f.owner.close();
    const replacement = new BrowserWindow({});
    await replacement.loadURL("file:///app/shell.html");
    f.panel.bindOwner(replacement, "/app");
    f.panel.publish(event(replacement), projection);
    await f.panel.open({ ...f.options, owner: replacement });
    expect(f.panel.state()).toMatchObject({ status: "ready", pending: false });
    expect(drawn(3).options.parent).toBe(replacement);
    // Late destruction events from the old window cannot fence its successor.
    f.owner.webContents.emit("destroyed");
    expect(f.panel.state()).toMatchObject({ status: "ready" });
  });
  it("waits for the updater host to become quiescent before rebinding", async () => {
    let quiet = false;
    const f = await fixture("hidden", () => quiet);
    f.window.close();
    f.owner.close();
    const replacement = new BrowserWindow({});
    await replacement.loadURL("file:///app/shell.html");
    f.panel.bindOwner(replacement, "/app");
    f.panel.publish(event(replacement), projection);
    expect(f.panel.state()).toEqual({ status: "unavailable" });
    quiet = true;
    f.panel.bindOwner(replacement, "/app");
    f.panel.publish(event(replacement), projection);
    expect(f.panel.state()).toMatchObject({ status: "ready" });
  });
  it("rebinds after the original direct operation receives a classified acknowledgement", async () => {
    const f = await fixture();
    const id = "d49013b5-0283-4c16-9a7d-578a9c22f1e9";
    f.panel.publish(event(f.owner), { ...projection, outcome: "pending" });
    f.panel.beginDirect(event(f.owner), id);
    f.panel.endDirect(event(f.owner), id, true, {
      phase: "idle",
      checkedAt: null,
    });
    f.panel.publish(event(f.owner), { ...projection, outcome: "applied" });
    f.panel.settleDirect(event(f.owner), {
      operationId: id,
      outcome: "applied",
    });
    f.window.close();
    f.owner.close();
    const replacement = new BrowserWindow({});
    await replacement.loadURL("file:///app/shell.html");
    f.panel.bindOwner(replacement, "/app");
    f.panel.publish(event(replacement), projection);
    expect(f.panel.state()).toMatchObject({ status: "ready" });
  });
  it.each([
    ["UPDATE_BROWSER_STATE_UNKNOWN", true],
    ["UPDATE_OUTCOME_UNKNOWN", false],
    ["UPDATE_RELEASE_UNCONFIRMED", false],
  ])(
    "admits the confirmed restart after a reply held by %s: %s",
    async (blockedBy, admitted) => {
      const f = await fixture();
      const first = "d49013b5-0283-4c16-9a7d-578a9c22f1e9";
      const restart = "b7a447f6-2337-4c99-b0ed-914d28164d65";
      f.panel.beginDirect(event(f.owner), first);
      f.panel.endDirect(event(f.owner), first, true, {
        phase: "ready",
        version: "1.0",
        deferred: false,
        blockedBy,
      });
      f.panel.settleDirect(event(f.owner), {
        operationId: first,
        outcome: "applied",
      });
      expect(f.panel.beginDirect(event(f.owner), restart)).toBe(admitted);
    },
  );
  it.each([
    { phase: "failed", code: "UPDATE_OUTCOME_UNKNOWN", recoveryRequired: true },
    { phase: "unavailable", code: "UPDATE_OUTCOME_UNKNOWN" },
    {
      phase: "ready",
      version: "1.0",
      deferred: false,
      blockedBy: "UPDATE_QUIT_ELIGIBILITY_UNCONFIRMED",
    },
    {
      phase: "idle",
      checkedAt: null,
      automaticUpdatePreference: {
        status: "unknown",
        enabled: false,
        code: "SETTINGS_UNAVAILABLE",
      },
    },
    {
      phase: "idle",
      checkedAt: null,
      installOnQuitPreference: {
        status: "blocked",
        enabled: false,
        code: "UPDATE_OUTCOME_UNKNOWN",
      },
    },
    {
      phase: "ready",
      version: "1.0",
      deferred: false,
      blockedBy: "UPDATE_OUTCOME_UNKNOWN",
    },
    { phase: "unexpected" },
  ])(
    "keeps an uncertain host result fenced despite a refusal acknowledgement: %j",
    async (result) => {
      const f = await fixture();
      const id = "d49013b5-0283-4c16-9a7d-578a9c22f1e9";
      f.panel.beginDirect(event(f.owner), id);
      f.panel.endDirect(event(f.owner), id, true, result);
      f.panel.publish(event(f.owner), { ...projection, outcome: "refused" });
      f.panel.settleDirect(event(f.owner), {
        operationId: id,
        outcome: "refused",
      });
      f.window.close();
      f.owner.close();
      const replacement = new BrowserWindow({});
      await replacement.loadURL("file:///app/shell.html");
      f.panel.bindOwner(replacement, "/app");
      f.panel.publish(event(replacement), projection);
      expect(f.panel.state()).toEqual({ status: "unavailable" });
    },
  );
  it.each(["in-flight", "reply-unobserved", "failed", "wrong-ack", "unknown"])(
    "does not rebind after a direct command with %s",
    async (condition) => {
      const f = await fixture();
      const id = "d49013b5-0283-4c16-9a7d-578a9c22f1e9";
      f.panel.publish(event(f.owner), { ...projection, outcome: "pending" });
      f.panel.beginDirect(event(f.owner), id);
      if (condition !== "in-flight")
        f.panel.endDirect(event(f.owner), id, condition !== "failed", {
          phase: "idle",
          checkedAt: null,
        });
      // An unrelated or stale ready observation cannot settle an in-flight
      // command, and a returned reply still needs the owner's later projection.
      if (condition === "in-flight")
        f.panel.publish(event(f.owner), projection);
      if (condition === "failed")
        f.panel.publish(event(f.owner), { ...projection, outcome: "applied" });
      if (condition === "wrong-ack")
        f.panel.settleDirect(event(f.owner), {
          operationId: "b7a447f6-2337-4c99-b0ed-914d28164d65",
          outcome: "applied",
        });
      if (condition === "unknown")
        f.panel.settleDirect(event(f.owner), {
          operationId: id,
          outcome: "unknown",
        });
      f.window.close();
      f.owner.close();
      const replacement = new BrowserWindow({});
      await replacement.loadURL("file:///app/shell.html");
      f.panel.bindOwner(replacement, "/app");
      f.panel.publish(event(replacement), projection);
      expect(f.panel.state()).toEqual({ status: "unavailable" });
      expect(replacement.webContents.send).not.toHaveBeenCalled();
    },
  );
  it("does not settle concurrent direct calls until all have returned and the owner classifies them", async () => {
    const f = await fixture();
    const first = "d49013b5-0283-4c16-9a7d-578a9c22f1e9";
    const second = "b7a447f6-2337-4c99-b0ed-914d28164d65";
    f.panel.publish(event(f.owner), { ...projection, outcome: "pending" });
    f.panel.beginDirect(event(f.owner), first);
    f.panel.beginDirect(event(f.owner), second);
    f.panel.endDirect(event(f.owner), first, true, {
      phase: "idle",
      checkedAt: null,
    });
    f.panel.settleDirect(event(f.owner), {
      operationId: first,
      outcome: "applied",
    });
    f.panel.publish(event(f.owner), { ...projection, outcome: "applied" });
    f.panel.endDirect(event(f.owner), second, true, {
      phase: "idle",
      checkedAt: null,
    });
    f.window.close();
    f.owner.close();
    const replacement = new BrowserWindow({});
    await replacement.loadURL("file:///app/shell.html");
    f.panel.bindOwner(replacement, "/app");
    f.panel.publish(event(replacement), projection);
    expect(f.panel.state()).toEqual({ status: "unavailable" });
  });
  it("rejects direct acknowledgements from another window or before the host reply", async () => {
    const f = await fixture();
    const id = "d49013b5-0283-4c16-9a7d-578a9c22f1e9";
    f.panel.beginDirect(event(f.owner), id);
    f.panel.settleDirect(event(f.owner), {
      operationId: id,
      outcome: "applied",
    });
    f.panel.endDirect(event(f.owner), id, true, {
      phase: "idle",
      checkedAt: null,
    });
    f.panel.settleDirect(event(f.window), {
      operationId: id,
      outcome: "applied",
    });
    f.window.close();
    f.owner.close();
    const replacement = new BrowserWindow({});
    await replacement.loadURL("file:///app/shell.html");
    f.panel.bindOwner(replacement, "/app");
    f.panel.publish(event(replacement), projection);
    expect(f.panel.state()).toEqual({ status: "unavailable" });
  });
  it.each(["closed", "render-process-gone", "destroyed", "navigation"])(
    "permanently fails closed after owner %s, preserving the original relay",
    async (kind) => {
      const f = await fixture();
      f.panel.relay(event(f.window), { kind: "check" });
      if (kind === "closed") f.owner.close();
      else if (kind === "navigation")
        f.owner.webContents.emit(
          "did-start-navigation",
          {},
          "file:///app/shell.html",
          false,
          true,
        );
      else f.owner.webContents.emit(kind);
      f.panel.publish(event(f.owner), projection);
      f.panel.settle(event(f.owner), { sequence: 1 });
      f.panel.relay(event(f.window), { kind: "check" });
      f.window.close();
      const replacement = new BrowserWindow({});
      await replacement.loadURL("file:///app/shell.html");
      f.panel.bindOwner(replacement, "/app");
      await f.panel.open({ ...f.options, owner: replacement });
      expect(f.panel.state()).toEqual({ status: "unavailable" });
      expect(harness.windows).toHaveLength(3);
      expect(f.owner.webContents.send).toHaveBeenCalledTimes(1);
      expect(replacement.webContents.send).not.toHaveBeenCalled();
    },
  );
  it("rejects invalid and reused direct identifiers before a new effect", async () => {
    const f = await fixture();
    const id = "d49013b5-0283-4c16-9a7d-578a9c22f1e9";
    expect(f.panel.beginDirect(event(f.owner), "invalid")).toBe(false);
    expect(f.panel.beginDirect(event(f.window), id)).toBe(false);
    expect(f.panel.beginDirect(event(f.owner), id)).toBe(true);
    expect(f.panel.beginDirect(event(f.owner), id)).toBe(false);
    f.panel.endDirect(event(f.owner), id, true, {
      phase: "idle",
      checkedAt: null,
    });
    f.panel.settleDirect(event(f.owner), {
      operationId: id,
      outcome: "applied",
    });
    expect(f.panel.beginDirect(event(f.owner), id)).toBe(false);
  });
  it.each(["pending", "unknown"] as const)(
    "fences a lost owner with a direct update %s and no panel relay",
    async (outcome) => {
      const f = await fixture();
      // A Settings or notification command can be unresolved without ever
      // entering the panel relay. Its projection is not permission to retry.
      f.panel.publish(event(f.owner), {
        ...projection,
        outcome,
        allowed: { ...projection.allowed, check: false, automatic: false },
      });
      f.owner.close();
      const replacement = new BrowserWindow({});
      await replacement.loadURL("file:///app/shell.html");
      f.panel.bindOwner(replacement, "/app");
      f.panel.publish(event(replacement), projection);
      await f.panel.open({ ...f.options, owner: replacement });
      f.panel.relay(event(f.window), { kind: "check" });
      expect(f.panel.state()).toEqual({ status: "unavailable" });
      expect(f.owner.webContents.send).not.toHaveBeenCalled();
      expect(replacement.webContents.send).not.toHaveBeenCalled();
    },
  );
  it("retains UNKNOWN through a later ready projection and panel reopening", async () => {
    const f = await fixture();
    f.panel.publish(event(f.owner), {
      ...projection,
      outcome: "unknown",
      update: {
        phase: "ready",
        version: "0.4.1",
        blockedBy: null,
        deferred: false,
      },
      allowed: { ...projection.allowed, check: false, automatic: false },
    });
    f.window.close();
    await f.panel.open(f.options);
    f.panel.relay(event(drawn(2)), { kind: "check" });
    expect(f.panel.state()).toMatchObject({
      projection: { outcome: "unknown" },
    });
    expect(f.owner.webContents.send).not.toHaveBeenCalled();
  });
  it("rechecks Quit/applying admission before open and relay", async () => {
    const f = await fixture();
    f.admission(false);
    f.panel.relay(event(f.window), { kind: "check" });
    f.window.close();
    await f.panel.open(f.options);
    expect(harness.windows).toHaveLength(2);
    expect(f.owner.webContents.send).not.toHaveBeenCalled();
  });
  it("rejects an intent after the exact owner URL changes, even before navigation notification", async () => {
    const f = await fixture();
    goTo(f.owner, "file:///app/shell.html#other");
    f.panel.relay(event(f.window), { kind: "check" });
    expect(f.owner.webContents.send).not.toHaveBeenCalled();
    expect(f.panel.state()).toEqual({ status: "unavailable" });
  });
  it("relays the offer shown by the panel without replacing it", async () => {
    const f = await fixture();
    f.panel.publish(event(f.owner), {
      ...projection,
      update: {
        phase: "available",
        version: "2",
        deferred: false,
        offer: "new",
      },
      allowed: { ...projection.allowed, download: true },
    });
    f.panel.relay(event(f.window), { kind: "download" });
    expect(f.owner.webContents.send).not.toHaveBeenCalled();
    f.panel.relay(event(f.window), { kind: "download", offer: "old" });
    expect(f.owner.webContents.send).toHaveBeenCalledExactlyOnceWith(
      updatesChannels.command,
      { sequence: 1, intent: { kind: "download", offer: "old" } },
    );
  });
  it("rejects a stale restart version and never sends the generic restart command", async () => {
    const f = await fixture();
    f.panel.publish(event(f.owner), {
      ...projection,
      update: {
        phase: "ready",
        version: "0.4.1",
        blockedBy: null,
        deferred: false,
      },
      allowed: { ...projection.allowed, "restart-confirmed": true },
    });
    f.panel.relay(event(f.window), { kind: "restart" });
    f.panel.relay(event(f.window), {
      kind: "restart-confirmed",
      version: "0.4.0",
    });
    expect(f.owner.webContents.send).not.toHaveBeenCalled();
    f.panel.relay(event(f.window), {
      kind: "restart-confirmed",
      version: "0.4.1",
    });
    expect(f.owner.webContents.send).toHaveBeenCalledExactlyOnceWith(
      updatesChannels.command,
      { sequence: 1, intent: { kind: "restart-confirmed", version: "0.4.1" } },
    );
  });
  it("denies navigation, new windows and webviews, and closes the panel without settling the command", async () => {
    const f = await fixture();
    f.panel.relay(event(f.window), { kind: "check" });
    for (const name of ["will-navigate", "will-attach-webview"]) {
      const preventDefault = vi.fn();
      f.window.webContents.emit(name, { preventDefault });
      expect(preventDefault).toHaveBeenCalledOnce();
    }
    expect(
      vi
        .mocked(f.window.webContents.setWindowOpenHandler)
        .mock.calls[0]?.[0]({
          url: "https://example.invalid/",
        } as HandlerDetails),
    ).toEqual({ action: "deny" });
    const preventDefault = vi.fn();
    f.window.webContents.emit(
      "before-input-event",
      { preventDefault },
      { type: "keyDown", key: "Escape" },
    );
    expect(f.window.destroyed).toBe(true);
    expect(f.panel.state()).toMatchObject({ pending: true });
  });
  it("withdraws malformed projection without settling pending", async () => {
    const f = await fixture();
    f.panel.relay(event(f.window), { kind: "check" });
    f.panel.publish(event(f.owner), { malformed: true });
    expect(f.panel.state()).toEqual({ status: "unavailable" });
    f.panel.publish(event(f.owner), projection);
    expect(f.panel.state()).toMatchObject({ pending: true });
  });
  it("contains load failure without discarding owner command state", async () => {
    const f = await fixture();
    f.panel.relay(event(f.window), { kind: "check" });
    f.window.close();
    harness.loadError = true;
    await expect(f.panel.open(f.options)).rejects.toThrow("load failure");
    expect(drawn(2).destroyed).toBe(true);
    expect(f.panel.state()).toMatchObject({ pending: true });
  });
});

describe("updates panel layout", () => {
  const css = fs.readFileSync(
    new URL("../renderer/release/update/update.css", import.meta.url),
    "utf8",
  );
  it("is compact, close to the About panel", () => {
    expect(UPDATES_PANEL_SIZE).toEqual({ width: 400, height: 340 });
    expect(css).toMatch(/\.native-updates \{[^}]*max-width: 400px;/u);
  });
  it("scrolls expanded notes instead of growing the panel", () => {
    expect(css).toMatch(
      /\.native-updates \.update-notes \{[^}]*max-height: 96px;[^}]*overflow: auto;/u,
    );
  });
});
