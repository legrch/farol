import { EventEmitter } from "node:events";
import { describe, expect, it, vi } from "vitest";
import {
  linuxConnectorParent,
  linuxElectron,
} from "../support/linux-app/layout.mjs";
import {
  cancellable,
  displayEnvironment,
  keepDictionaryLocal,
  keepNamesLocal,
  paintUnshown,
} from "../support/electron.mjs";

describe("hidden Electron fixture support", () => {
  it("passes the virtual display on Linux only", () => {
    const environment = { DISPLAY: ":99", XAUTHORITY: "/a", HOME: "/h" };
    expect(displayEnvironment(environment, "linux")).toEqual({
      DISPLAY: ":99",
      XAUTHORITY: "/a",
    });
    expect(displayEnvironment({}, "linux")).toEqual({});
    expect(displayEnvironment(environment, "darwin")).toEqual({});
  });

  it("keeps the Linux spelling dictionary on loopback", () => {
    const app = new EventEmitter();
    const created = { setSpellCheckerDictionaryDownloadURL: vi.fn() };
    keepDictionaryLocal(app, "darwin");
    expect(app.listenerCount("session-created")).toBe(0);
    keepDictionaryLocal(app, "linux");
    app.emit("session-created", created);
    expect(created.setSpellCheckerDictionaryDownloadURL).toHaveBeenCalledWith(
      expect.stringMatching(/^http:\/\/127\.0\.0\.1:\d+\/$/u),
    );
  });

  it("resolves no outside name on Linux", () => {
    const app = { commandLine: { appendSwitch: vi.fn() } };
    keepNamesLocal(app, "darwin");
    expect(app.commandLine.appendSwitch).not.toHaveBeenCalled();
    keepNamesLocal(app, "linux");
    expect(app.commandLine.appendSwitch).toHaveBeenCalledExactlyOnceWith(
      "host-resolver-rules",
      "MAP * ~NOTFOUND, EXCLUDE localhost, EXCLUDE 127.0.0.1",
    );
  });

  it("paints a window created unshown on Linux, and changes no other", () => {
    class BrowserWindow {
      static getAllWindows = () => ["all"];
      constructor(options) {
        this.options = options;
      }
    }
    const electron = { app: {}, BrowserWindow };
    expect(paintUnshown(electron, "darwin")).toBe(electron);
    const linux = paintUnshown(electron, "linux");
    expect(linux.app).toBe(electron.app);
    expect(linux.BrowserWindow.getAllWindows()).toEqual(["all"]);
    const hidden = { show: false, webPreferences: { sandbox: true } };
    const window = new linux.BrowserWindow(hidden);
    expect(window).toBeInstanceOf(BrowserWindow);
    expect(window.options).toEqual({
      show: false,
      webPreferences: { sandbox: true, offscreen: true },
    });
    expect(hidden.webPreferences).toEqual({ sandbox: true });
    const shown = { show: true };
    expect(new linux.BrowserWindow(shown).options).toBe(shown);
  });

  it("lets only the shim of the Linux application reach Electron", () => {
    let resolve;
    linuxElectron("/r").setup({
      onResolve: (_options, callback) => {
        resolve = callback;
      },
    });
    const shim = "/r/tests/support/linux-app/electron.cjs";
    expect(resolve({ importer: "/r/src/main.ts" })).toEqual({ path: shim });
    expect(resolve({ importer: shim })).toEqual({
      path: "electron",
      external: true,
    });
  });

  it("puts the connector's root in Linux's shared temporary directory", async () => {
    let load;
    linuxConnectorParent("/r").setup({
      onLoad: (_options, callback) => {
        load = callback;
      },
    });
    const { connectorParent } = await import(
      "data:text/javascript," +
        encodeURIComponent(
          load({ path: "/r/apps/desktop/mcp/engine/parent.ts" }).contents,
        )
    );
    expect(connectorParent).toBe("/tmp");
    expect(load({ path: "/other/mcp/engine/parent.ts" })).toBeUndefined();
  });

  it.each(["SIGINT", "SIGTERM"])("stops the owned child on %s", (signal) => {
    const source = new EventEmitter();
    const child = { kill: vi.fn() };
    const run = cancellable(source);
    run.own(child);
    expect(child.kill).not.toHaveBeenCalled();
    source.emit(signal);
    expect(child.kill).toHaveBeenCalledWith("SIGTERM");
  });

  it("stops a child that starts after the run was cancelled", () => {
    const source = new EventEmitter();
    const child = { kill: vi.fn() };
    const run = cancellable(source);
    source.emit("SIGTERM");
    run.own(child);
    expect(child.kill).toHaveBeenCalledWith("SIGTERM");
  });
});
