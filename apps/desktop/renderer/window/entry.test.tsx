import { act } from "react";
import { afterEach, expect, it, vi } from "vitest";
import {
  defaultNavigationShortcuts,
  parseNavigationShortcuts,
} from "../../ipc/shell/shortcuts";

const mocks = vi.hoisted(() => ({
  controller: vi.fn(() => {
    throw new Error("GUIDE_TOUCHED_CONTROLLER");
  }),
  shell: vi.fn(() => {
    throw new Error("GUIDE_TOUCHED_SHELL");
  }),
}));
vi.mock("./controller", () => ({
  WindowController: mocks.controller,
}));
vi.mock("../shell/Shell", () => ({
  Shell: mocks.shell,
}));

const browserWindow = window;

afterEach(async () => {
  await act(async () => browserWindow.dispatchEvent(new Event("pagehide")));
  document.body.innerHTML = "";
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  vi.clearAllMocks();
});

async function enter(url: string) {
  vi.resetModules();
  const bridge = vi.fn(() => {
    throw new Error("GUIDE_TOUCHED_BRIDGE");
  });
  const storage = vi.spyOn(Storage.prototype, "getItem");
  const writes = vi.spyOn(Storage.prototype, "setItem");
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal(
    "window",
    new Proxy(browserWindow, {
      get(target, key) {
        if (key === "location") return new URL(url);
        if (key === "farol") return bridge();
        if (key === "addEventListener")
          return target.addEventListener.bind(target);
        return Reflect.get(target, key, target);
      },
    }),
  );
  document.body.innerHTML = '<div id="root"></div>';
  await act(async () => {
    await import("./entry");
  });
  return { bridge, storage, writes };
}

it("renders the existing guide open without a preload bridge, controller or stored state", async () => {
  const { bridge, storage, writes } = await enter(
    "file:///controlled/Farol%20Dev.app/Contents/Resources/app/shell.html#farol-connection-guide",
  );
  expect(document.title).toBe("Farol connection guide");
  const guide =
    document.querySelector<HTMLDetailsElement>(".connection-guide")!;
  expect(guide.open).toBe(true);
  expect(guide.querySelectorAll("li")).toHaveLength(4);
  expect(guide.textContent).toContain("Sign in.");
  expect(guide.textContent).toContain("inspect it before trying again");
  expect(document.querySelectorAll("button, input, a")).toHaveLength(0);
  expect(bridge).not.toHaveBeenCalled();
  expect(mocks.controller).not.toHaveBeenCalled();
  expect(mocks.shell).not.toHaveBeenCalled();
  expect(storage).not.toHaveBeenCalled();
  expect(writes).not.toHaveBeenCalled();
});

it.each([
  "https://example.invalid/shell.html#farol-connection-guide",
  "file://remote-host/app/shell.html#farol-connection-guide",
  "file:///controlled/other.html#farol-connection-guide",
  "file:///controlled/shell.html?provider=anything#farol-connection-guide",
  "file:///controlled/shell.html#unsupported-guide",
])("refuses unsupported guide document mode: %s", async (url) => {
  await expect(enter(url)).rejects.toThrow("GUIDE_DOCUMENT_MODE_INVALID");
  expect(document.getElementById("root")?.childElementCount).toBe(0);
  expect(mocks.controller).not.toHaveBeenCalled();
  expect(mocks.shell).not.toHaveBeenCalled();
});

const APPEARANCE = "farol.appearance.v1";
const SHORTCUTS = "farol.navigation-shortcuts.v1";

// The application document, over a controller that only records what it is given.
async function start(
  refusal?: "appearance" | "shortcuts",
  started: Promise<void> = Promise.resolve(),
) {
  vi.resetModules();
  const controller = {
    appearance: vi.fn(() => {
      if (refusal === "appearance") throw new Error("REFUSED");
    }),
    shortcuts: vi.fn(async () => {
      if (refusal === "shortcuts") throw new Error("REFUSED");
    }),
    start: vi.fn(() => started),
    dispose: vi.fn(),
  };
  let keep!: [(value: unknown) => void, (value: unknown) => void];
  mocks.controller.mockImplementationOnce(function (...args: unknown[]) {
    keep = [args[1], args[2]] as typeof keep;
    return controller as never;
  } as never);
  mocks.shell.mockImplementation((() => null) as never);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal(
    "window",
    new Proxy(browserWindow, {
      get(target, key) {
        if (key === "location") return new URL("file:///controlled/shell.html");
        if (key === "farol") return {};
        if (key === "addEventListener")
          return target.addEventListener.bind(target);
        return Reflect.get(target, key, target);
      },
    }),
  );
  document.body.innerHTML = '<div id="root"></div>';
  await act(async () => {
    await import("./entry");
  });
  return { controller, keep };
}

it("keeps how the window looks and its shortcuts under their two keys", async () => {
  localStorage.clear();
  const { controller, keep } = await start();
  expect(controller.appearance).not.toHaveBeenCalled();
  expect(controller.shortcuts).not.toHaveBeenCalled();
  keep[0]({ theme: "light" });
  keep[1]({ a: "b" });
  expect(localStorage.getItem(APPEARANCE)).toBe('{"theme":"light"}');
  expect(localStorage.getItem(SHORTCUTS)).toBe('{"a":"b"}');
  localStorage.clear();
});

it.each([
  [{ theme: "light", accent: "iris", font: "geist" }, true],
  [{ theme: "graphite", accent: "cobalt", font: "system" }, true],
  [{ theme: "system", accent: "amber", font: "system", more: 1 }, true],
  [{ theme: "dark", accent: "iris", font: "geist" }, false],
  [{ theme: "light", accent: "red", font: "geist" }, false],
  [{ theme: "light", accent: "iris", font: "serif" }, false],
  [{ accent: "iris", font: "geist" }, false],
  [{ theme: "light", font: "geist" }, false],
  [{ theme: "light", accent: "iris" }, false],
  ["light", false],
  [null, false],
])("takes a stored appearance only whole: %j", async (stored, taken) => {
  localStorage.setItem(APPEARANCE, JSON.stringify(stored));
  const { controller } = await start();
  if (taken) {
    const { theme, accent, font } = stored as Record<string, string>;
    expect(controller.appearance).toHaveBeenCalledExactlyOnceWith({
      theme,
      accent,
      font,
    });
  } else expect(controller.appearance).not.toHaveBeenCalled();
  localStorage.clear();
});

it("activates stored shortcuts after the start", async () => {
  const value = { ...defaultNavigationShortcuts, home: 0 };
  const parsed = parseNavigationShortcuts(value);
  expect(parsed).not.toBeNull();
  localStorage.setItem(SHORTCUTS, JSON.stringify(defaultNavigationShortcuts));
  let finish!: () => void;
  const started = new Promise<void>((resolve) => {
    finish = resolve;
  });
  const { controller } = await start(undefined, started);
  expect(controller.start).toHaveBeenCalledOnce();
  expect(controller.shortcuts).not.toHaveBeenCalled();
  // They are read only once the start is over, so the newer value counts.
  localStorage.setItem(SHORTCUTS, JSON.stringify(value));
  await act(async () => finish());
  expect(controller.shortcuts).toHaveBeenCalledExactlyOnceWith(parsed);
  localStorage.clear();
});

it.each(["appearance", "shortcuts"] as const)(
  "goes on when the stored %s are refused",
  async (refusal) => {
    localStorage.setItem(
      APPEARANCE,
      JSON.stringify({ theme: "light", accent: "iris", font: "geist" }),
    );
    localStorage.setItem(SHORTCUTS, JSON.stringify(defaultNavigationShortcuts));
    const { controller } = await start(refusal);
    expect(controller.start).toHaveBeenCalledOnce();
    expect(controller[refusal]).toHaveBeenCalledOnce();
    localStorage.clear();
  },
);

it("starts with the defaults over storage that cannot be read or written", async () => {
  vi.spyOn(globalThis, "localStorage", "get").mockImplementation(() => {
    throw new Error("DENIED");
  });
  const { controller, keep } = await start();
  expect(controller.appearance).not.toHaveBeenCalled();
  expect(controller.shortcuts).not.toHaveBeenCalled();
  expect(() => keep[0]({})).not.toThrow();
  expect(() => keep[1]({})).not.toThrow();
});
