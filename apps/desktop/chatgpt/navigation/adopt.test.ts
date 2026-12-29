import { describe, expect, it, vi } from "vitest";
import {
  adoptPopupWindow,
  type AdoptedPopup,
  type PopupAdoptionPorts,
} from "./adopt";
const HOME = "https://chatgpt.com/";
const PAGE = "https://chatgpt.com/c/1";
const NEXT = "https://chatgpt.com/c/2";
type Gate = "installed" | "failed" | "stale";

const flush = () => new Promise<void>((resolve) => setTimeout(resolve, 0));

// A gate install the test settles by hand, so an in-page change can land
// while an earlier install is still pending.
function pendingInstalls() {
  const resolvers: Array<(result: Gate) => void> = [];
  const next = () =>
    new Promise<Gate>((resolve) => {
      resolvers.push(resolve);
    });
  return {
    next,
    settle: (index: number, result: Gate) => resolvers[index]?.(result),
  };
}

type PopupListener = (...args: never[]) => unknown;

function popupHarness(
  options: {
    hiddenFirst?: boolean;
    requireApp?: boolean;
    gate?: Gate | (() => Promise<Gate>);
    destroyed?: boolean;
  } = {},
) {
  const log: string[] = [];
  const state = { destroyed: options.destroyed ?? false, gate: options.gate };
  const popupListeners = new Map<string, PopupListener[]>();
  const contentsListeners = new Map<string, PopupListener[]>();
  const record = (
    into: Map<string, PopupListener[]>,
    event: string,
    listener: PopupListener,
  ) => into.set(event, [...(into.get(event) ?? []), listener]);
  const popup: AdoptedPopup = {
    webContents: {
      on: ((event: string, listener: PopupListener) => {
        log.push(`contents.on:${event}`);
        record(contentsListeners, event, listener);
      }) as AdoptedPopup["webContents"]["on"],
      getURL: () => "",
    },
    isDestroyed: () => state.destroyed,
    hide: () => log.push("popup.hide"),
    destroy: () => {
      state.destroyed = true;
      log.push("popup.destroy");
    },
    on: ((event: string, listener: PopupListener) => {
      log.push(`popup.on:${event}`);
      record(popupListeners, event, listener);
    }) as AdoptedPopup["on"],
    once: ((event: string, listener: PopupListener) => {
      log.push(`popup.once:${event}`);
      record(popupListeners, event, listener);
    }) as AdoptedPopup["once"],
  };
  const ports: PopupAdoptionPorts<AdoptedPopup> = {
    books: {
      add: () => log.push("books.add"),
      resetGeneration: () => log.push("books.reset"),
      release: () => log.push("books.release"),
      markReady: () => log.push("books.ready"),
      advanceGeneration: () => log.push("books.advance"),
      ungate: () => log.push("books.ungate"),
      gate: () => log.push("books.gate"),
    },
    harden: () => log.push("harden"),
    hiddenFirst: () => options.hiddenFirst ?? false,
    requireApp: () => options.requireApp ?? false,
    reconcile: () => log.push("reconcile"),
    installGate: () => {
      log.push("install-gate");
      return typeof state.gate === "function"
        ? state.gate()
        : Promise.resolve(state.gate ?? "installed");
    },
  };
  adoptPopupWindow(popup, ports);
  const emit = (
    from: Map<string, PopupListener[]>,
    event: string,
    ...args: unknown[]
  ) => {
    for (const listener of from.get(event) ?? [])
      (listener as (...rest: unknown[]) => unknown)(...args);
  };
  return {
    log,
    state,
    popupEvent: (event: string) => emit(popupListeners, event),
    contentsEvent: (event: string, ...args: unknown[]) =>
      emit(contentsListeners, event, ...args),
  };
}

describe("adopting a popup", () => {
  it("books it, hardens it and listens for its close, in that order", () => {
    const h = popupHarness();
    expect(h.log).toEqual([
      "books.add",
      "books.reset",
      "harden",
      "popup.on:closed",
    ]);
    h.popupEvent("closed");
    expect(h.log.at(-1)).toBe("books.release");
  });

  it("hides a popup that waits for a presentation and shows it once ready", () => {
    const h = popupHarness({ hiddenFirst: true });
    expect(h.log.slice(-2)).toEqual(["popup.hide", "popup.once:ready-to-show"]);
    h.log.length = 0;
    h.popupEvent("ready-to-show");
    expect(h.log).toEqual(["books.ready", "reconcile"]);
  });

  it("ignores ready-to-show of a destroyed popup", () => {
    const h = popupHarness({ hiddenFirst: true, destroyed: true });
    h.log.length = 0;
    h.popupEvent("ready-to-show");
    expect(h.log).toEqual([]);
  });

  it("registers no navigation listener on an ordinary surface", () => {
    const h = popupHarness();
    expect(h.log.filter((entry) => entry.startsWith("contents.on"))).toEqual(
      [],
    );
  });

  it("on a protected surface listens to navigation, load and in-page change in that order", () => {
    const h = popupHarness({ requireApp: true });
    expect(h.log.slice(4)).toEqual([
      "contents.on:did-redirect-navigation",
      "contents.on:did-start-navigation",
      "contents.on:did-finish-load",
      "contents.on:did-navigate-in-page",
      "contents.on:did-fail-load",
      "contents.on:render-process-gone",
    ]);
  });

  it("hides a protected popup at every full main-frame navigation and drops its gate", () => {
    const h = popupHarness({ requireApp: true });
    h.log.length = 0;
    h.contentsEvent("did-start-navigation", {}, NEXT, false, true);
    expect(h.log).toEqual(["books.advance", "books.ungate", "popup.hide"]);
    h.log.length = 0;
    h.contentsEvent("did-start-navigation", {}, NEXT, true, true);
    h.contentsEvent("did-start-navigation", {}, NEXT, false, false);
    expect(h.log).toEqual([]);
    h.state.destroyed = true;
    h.contentsEvent("did-start-navigation", {}, NEXT, false, true);
    expect(h.log).toEqual([]);
  });

  it("gates and reconciles a protected popup once its gate is installed", async () => {
    const h = popupHarness({ requireApp: true });
    h.log.length = 0;
    h.contentsEvent("did-finish-load");
    expect(h.log).toEqual(["install-gate"]);
    await flush();
    expect(h.log).toEqual(["install-gate", "books.gate", "reconcile"]);
  });

  it("fails closed: a popup whose gate cannot be installed is destroyed, never gated", async () => {
    const h = popupHarness({ requireApp: true, gate: "failed" });
    h.log.length = 0;
    h.contentsEvent("did-finish-load");
    await flush();
    expect(h.log).toEqual(["install-gate", "popup.destroy"]);
  });

  it("does not destroy a popup that is already gone", async () => {
    const h = popupHarness({ requireApp: true, gate: "failed" });
    h.state.destroyed = true;
    h.log.length = 0;
    h.contentsEvent("did-finish-load");
    await flush();
    expect(h.log).toEqual(["install-gate"]);
  });

  it("does nothing for a stale gate", async () => {
    const h = popupHarness({ requireApp: true, gate: "stale" });
    h.log.length = 0;
    h.contentsEvent("did-finish-load");
    await flush();
    expect(h.log).toEqual(["install-gate"]);
  });

  it("advances the popup generation and rechecks the gate on an in-page change", async () => {
    const h = popupHarness({ requireApp: true, gate: "failed" });
    h.log.length = 0;
    h.contentsEvent("did-navigate-in-page", {}, NEXT, false);
    expect(h.log).toEqual([]);
    h.contentsEvent("did-navigate-in-page", {}, NEXT, true);
    expect(h.log).toEqual(["books.advance", "install-gate"]);
    await flush();
    expect(h.log.at(-1)).toBe("popup.destroy");
  });

  it("keeps a popup whose in-page gate check is stale", async () => {
    const h = popupHarness({ requireApp: true, gate: "stale" });
    h.log.length = 0;
    h.contentsEvent("did-navigate-in-page", {}, NEXT, true);
    await flush();
    expect(h.log).toEqual(["books.advance", "install-gate"]);
  });

  it("gates and reconciles once when an in-page change supersedes a pending install", async () => {
    const installs = pendingInstalls();
    const h = popupHarness({ requireApp: true, gate: installs.next });
    h.log.length = 0;
    h.contentsEvent("did-finish-load");
    h.contentsEvent("did-navigate-in-page", {}, NEXT, true);
    installs.settle(0, "stale");
    await flush();
    expect(h.log).toEqual(["install-gate", "books.advance", "install-gate"]);
    installs.settle(1, "installed");
    await flush();
    expect(h.log.filter((entry) => entry === "books.gate")).toHaveLength(1);
    expect(h.log.filter((entry) => entry === "reconcile")).toHaveLength(1);
    expect(h.log.at(-1)).toBe("reconcile");
  });

  it("never gates a popup whose replacement install is stale or fails", async () => {
    const stale = pendingInstalls();
    const a = popupHarness({ requireApp: true, gate: stale.next });
    a.log.length = 0;
    a.contentsEvent("did-finish-load");
    a.contentsEvent("did-navigate-in-page", {}, NEXT, true);
    stale.settle(0, "stale");
    stale.settle(1, "stale");
    await flush();
    expect(a.log).not.toContain("books.gate");
    expect(a.log).not.toContain("reconcile");
    expect(a.log).not.toContain("popup.destroy");

    const failing = pendingInstalls();
    const b = popupHarness({ requireApp: true, gate: failing.next });
    b.log.length = 0;
    b.contentsEvent("did-finish-load");
    b.contentsEvent("did-navigate-in-page", {}, NEXT, true);
    failing.settle(0, "stale");
    failing.settle(1, "failed");
    await flush();
    expect(b.log).not.toContain("books.gate");
    expect(b.log.at(-1)).toBe("popup.destroy");
  });

  it("does not gate again for an in-page change after the popup was gated", async () => {
    const h = popupHarness({ requireApp: true });
    h.contentsEvent("did-finish-load");
    await flush();
    h.log.length = 0;
    h.contentsEvent("did-navigate-in-page", {}, NEXT, true);
    await flush();
    expect(h.log).toEqual(["books.advance", "install-gate"]);
  });

  it("does not gate a popup whose document a full navigation replaced", async () => {
    const installs = pendingInstalls();
    const h = popupHarness({ requireApp: true, gate: installs.next });
    h.log.length = 0;
    h.contentsEvent("did-finish-load");
    h.contentsEvent("did-navigate-in-page", {}, NEXT, true);
    h.contentsEvent("did-start-navigation", {}, PAGE, false, true);
    installs.settle(0, "stale");
    installs.settle(1, "installed");
    await flush();
    expect(h.log).not.toContain("books.gate");
    expect(h.log).not.toContain("reconcile");
  });

  it("ends the wait, without gating, when the followed navigation fails after an in-page change", async () => {
    const installs = pendingInstalls();
    const h = popupHarness({ requireApp: true, gate: installs.next });
    h.log.length = 0;
    h.contentsEvent("did-start-navigation", {}, PAGE, false, true);
    h.contentsEvent("did-finish-load");
    h.contentsEvent("did-navigate-in-page", {}, NEXT, true);
    h.contentsEvent("did-fail-load", {}, -105, "ERR", PAGE, true);
    installs.settle(0, "stale");
    installs.settle(1, "installed");
    await flush();
    expect(h.log).not.toContain("books.gate");
    expect(h.log).not.toContain("reconcile");
  });

  it("still ignores the failure of an earlier full popup navigation after an in-page change", async () => {
    const installs = pendingInstalls();
    const h = popupHarness({ requireApp: true, gate: installs.next });
    h.log.length = 0;
    h.contentsEvent("did-start-navigation", {}, PAGE, false, true);
    h.contentsEvent("did-start-navigation", {}, NEXT, false, true);
    h.contentsEvent("did-finish-load");
    h.contentsEvent("did-navigate-in-page", {}, HOME, true);
    h.contentsEvent("did-fail-load", {}, -105, "ERR", PAGE, true);
    installs.settle(0, "stale");
    installs.settle(1, "installed");
    await flush();
    expect(h.log).toContain("books.gate");
    expect(h.log).toContain("reconcile");
  });

  it("lets only the latest install gate the popup, whichever order they resolve in", async () => {
    const gates = (log: string[]) =>
      log.filter((entry) => entry === "books.gate").length;
    const early = pendingInstalls();
    const a = popupHarness({ requireApp: true, gate: early.next });
    a.log.length = 0;
    a.contentsEvent("did-navigate-in-page", {}, NEXT, true);
    a.contentsEvent("did-finish-load");
    early.settle(0, "installed");
    await flush();
    expect(gates(a.log)).toBe(0);
    early.settle(1, "installed");
    await flush();
    expect(gates(a.log)).toBe(1);
    expect(a.log.filter((entry) => entry === "reconcile")).toHaveLength(1);

    const late = pendingInstalls();
    const b = popupHarness({ requireApp: true, gate: late.next });
    b.log.length = 0;
    b.contentsEvent("did-navigate-in-page", {}, NEXT, true);
    b.contentsEvent("did-finish-load");
    late.settle(1, "installed");
    await flush();
    late.settle(0, "installed");
    await flush();
    expect(gates(b.log)).toBe(1);
    expect(b.log.filter((entry) => entry === "reconcile")).toHaveLength(1);
  });

  it("ignores a superseded install that succeeds while its replacement is pending", async () => {
    const installs = pendingInstalls();
    const h = popupHarness({ requireApp: true, gate: installs.next });
    h.log.length = 0;
    h.contentsEvent("did-finish-load");
    h.contentsEvent("did-navigate-in-page", {}, NEXT, true);
    installs.settle(0, "installed");
    await flush();
    expect(h.log).not.toContain("books.gate");
    expect(h.log).not.toContain("reconcile");
    installs.settle(1, "installed");
    await flush();
    expect(h.log.filter((entry) => entry === "books.gate")).toHaveLength(1);
    expect(h.log.filter((entry) => entry === "reconcile")).toHaveLength(1);
  });

  it("ends the wait when the popup fails to load or its renderer is lost", async () => {
    const afterwards = async (
      end: (h: ReturnType<typeof popupHarness>) => void,
    ) => {
      const installs = pendingInstalls();
      const h = popupHarness({ requireApp: true, gate: installs.next });
      h.log.length = 0;
      h.contentsEvent("did-finish-load");
      h.contentsEvent("did-navigate-in-page", {}, NEXT, true);
      end(h);
      installs.settle(0, "stale");
      installs.settle(1, "installed");
      await flush();
      return h.log;
    };
    for (const end of [
      (h: ReturnType<typeof popupHarness>) =>
        h.contentsEvent("did-fail-load", {}, -105, "ERR", NEXT, true),
      (h: ReturnType<typeof popupHarness>) =>
        h.contentsEvent("render-process-gone"),
    ]) {
      const log = await afterwards(end);
      expect(log).not.toContain("books.gate");
      expect(log).not.toContain("reconcile");
      expect(log).not.toContain("popup.destroy");
    }
  });

  it("keeps the wait through a cancellation or a subframe failure", async () => {
    const installs = pendingInstalls();
    const h = popupHarness({ requireApp: true, gate: installs.next });
    h.log.length = 0;
    h.contentsEvent("did-finish-load");
    h.contentsEvent("did-navigate-in-page", {}, NEXT, true);
    h.contentsEvent("did-fail-load", {}, -3, "ERR_ABORTED", NEXT, true);
    h.contentsEvent("did-fail-load", {}, -105, "ERR", NEXT, false);
    installs.settle(0, "stale");
    installs.settle(1, "installed");
    await flush();
    expect(h.log.filter((entry) => entry === "books.gate")).toHaveLength(1);
  });

  it("ignores an older popup install that fails while the newer one is pending", async () => {
    const installs = pendingInstalls();
    const h = popupHarness({ requireApp: true, gate: installs.next });
    h.log.length = 0;
    h.contentsEvent("did-navigate-in-page", {}, NEXT, true);
    h.contentsEvent("did-finish-load");
    installs.settle(0, "failed");
    await flush();
    expect(h.log).not.toContain("popup.destroy");
    installs.settle(1, "installed");
    await flush();
    expect(h.log.filter((entry) => entry === "books.gate")).toHaveLength(1);
    expect(h.log.filter((entry) => entry === "reconcile")).toHaveLength(1);
  });

  it("ignores a popup install failure that arrives after the wait ended", async () => {
    const installs = pendingInstalls();
    const h = popupHarness({ requireApp: true, gate: installs.next });
    h.log.length = 0;
    h.contentsEvent("did-finish-load");
    h.contentsEvent("render-process-gone");
    installs.settle(0, "failed");
    await flush();
    expect(h.log).not.toContain("popup.destroy");

    const latest = pendingInstalls();
    const b = popupHarness({ requireApp: true, gate: latest.next });
    b.log.length = 0;
    b.contentsEvent("did-finish-load");
    latest.settle(0, "failed");
    await flush();
    expect(b.log).toContain("popup.destroy");
  });

  it("ignores a late load failure of an earlier popup navigation", async () => {
    const installs = pendingInstalls();
    const h = popupHarness({ requireApp: true, gate: installs.next });
    h.log.length = 0;
    h.contentsEvent("did-start-navigation", {}, PAGE, false, true);
    h.contentsEvent("did-start-navigation", {}, NEXT, false, true);
    h.contentsEvent("did-finish-load");
    // Navigation PAGE fails after NEXT finished and started its install.
    h.contentsEvent("did-fail-load", {}, -105, "ERR", PAGE, true);
    installs.settle(0, "installed");
    await flush();
    expect(h.log.filter((entry) => entry === "books.gate")).toHaveLength(1);
    expect(h.log.filter((entry) => entry === "reconcile")).toHaveLength(1);
  });

  it("follows a redirect to the failure of the navigation being followed", async () => {
    const installs = pendingInstalls();
    const h = popupHarness({ requireApp: true, gate: installs.next });
    h.log.length = 0;
    h.contentsEvent("did-start-navigation", {}, PAGE, false, true);
    h.contentsEvent("did-redirect-navigation", {}, NEXT, false, true);
    h.contentsEvent("did-finish-load");
    h.contentsEvent("did-fail-load", {}, -105, "ERR", NEXT, true);
    installs.settle(0, "installed");
    await flush();
    expect(h.log).not.toContain("books.gate");
  });
});

describe("a sign-in popup that cannot be used", () => {
  function popup() {
    const listeners = new Map<string, ((...args: unknown[]) => void)[]>();
    const on = (event: string, listener: (...args: unknown[]) => void) =>
      listeners.set(event, [...(listeners.get(event) ?? []), listener]);
    const state = { destroyed: false, url: "https://accounts.google.com/a" };
    const failed = vi.fn();
    const noop = () => {};
    adoptPopupWindow(
      {
        webContents: { on, getURL: () => state.url },
        isDestroyed: () => state.destroyed,
        hide: noop,
        destroy: () => {
          state.destroyed = true;
        },
        on,
        once: on,
      } as unknown as AdoptedPopup,
      {
        books: new Proxy({}, { get: () => noop }),
        harden: noop,
        hiddenFirst: () => false,
        requireApp: () => false,
        reconcile: noop,
        installGate: async () => "installed",
        failed,
      } as unknown as PopupAdoptionPorts<AdoptedPopup>,
    );
    const emit = (event: string, ...args: unknown[]) => {
      for (const listener of listeners.get(event) ?? []) listener(...args);
    };
    return { state, failed, emit };
  }

  it.each([
    ["does not load", "did-fail-load", [{}, -106, "", "u", true], undefined],
    ["crashes", "render-process-gone", [], undefined],
    ["stays blank", "did-stop-loading", [], ""],
  ])("is closed and named when it %s", (_name, event, args, url) => {
    const h = popup();
    if (url !== undefined) h.state.url = url;
    h.emit(event, ...args);
    h.emit(event, ...args);
    expect([h.state.destroyed, h.failed.mock.calls.length]).toEqual([true, 1]);
  });

  it.each([
    ["a cancelled load", "did-fail-load", [{}, -3, "", "u", true]],
    ["a failed frame", "did-fail-load", [{}, -106, "", "u", false]],
    ["a loaded page", "did-stop-loading", []],
  ])("is left alone after %s", (_name, event, args) => {
    const h = popup();
    h.emit(event, ...args);
    expect([h.state.destroyed, h.failed.mock.calls.length]).toEqual([false, 0]);
  });

  it("says nothing once the owner is closing it", () => {
    const h = popup();
    h.emit("close");
    h.state.url = "";
    h.emit("did-stop-loading");
    expect(h.failed).not.toHaveBeenCalled();
  });

  it("is left alone when a superseded navigation fails late", () => {
    const h = popup();
    h.emit("did-start-navigation", {}, "https://a.example/", false, true);
    h.emit("did-start-navigation", {}, "https://b.example/", false, true);
    h.emit("did-fail-load", {}, -106, "", "https://a.example/", true);
    expect(h.state.destroyed).toBe(false);
  });

  it("is closed and named when nothing answers", () => {
    vi.useFakeTimers();
    try {
      const silent = popup();
      const answered = popup();
      answered.emit("did-navigate", {}, "https://a.example/");
      const closed = popup();
      closed.emit("close");
      vi.advanceTimersByTime(30_000);
      expect(
        [silent, answered, closed].map((h) => h.failed.mock.calls.length),
      ).toEqual([1, 0, 0]);
    } finally {
      vi.useRealTimers();
    }
  });
});
