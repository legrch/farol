import { EventEmitter } from "node:events";
import { describe, expect, it, vi } from "vitest";
import {
  cancellable,
  displayEnvironment,
  keepDictionaryLocal,
  keepNamesLocal,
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
