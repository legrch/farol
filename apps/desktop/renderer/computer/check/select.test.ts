import { published } from "../../../../../tests/fixtures/steps";
import { describe, expect, it, vi } from "vitest";
import { readySettings } from "../../../../../tests/renderer/setup-fixture";
import type { WindowSnapshot } from "../../contract/snapshot";
import { keepChoice, selectApp } from "./select";

const chosen = {
  appName: "Farol",
  nameValid: true,
  tunnelId: "synthetic-tunnel" as string | null,
  connectorGeneration: 1,
};
const port = (busy = false) => ({
  busy: { current: busy },
  run: vi.fn(async () => null),
});

describe("saving the app's name", () => {
  it("sends the name once, for this tunnel", async () => {
    const p = port();
    await selectApp(p, chosen);
    expect(p.run.mock.calls).toEqual([
      [
        {
          kind: "connector.select-chatgpt-app",
          name: "Farol",
          tunnelId: "synthetic-tunnel",
          connectorGeneration: 1,
        },
      ],
    ]);
  });

  it.each([
    ["an invalid name", { nameValid: false }, false],
    ["no tunnel", { tunnelId: null }, false],
    ["a save under way", {}, true],
  ])("sends nothing with %s", async (_case, change, busy) => {
    const p = port(busy);
    await selectApp(p, { ...chosen, ...change });
    expect(p.run).not.toHaveBeenCalled();
  });
});

describe("keeping the shown name before a test", () => {
  const window_ = (state: "applied" | "refused", moved = false) => {
    const settings = readySettings(true);
    const destination = { area: "setup", setupStep: "attachment" };
    let latest = {
      destination,
      configuration: published(settings),
    } as unknown as WindowSnapshot;
    const p = {
      busy: { current: false },
      saving: vi.fn(),
      snapshot: () => latest,
      run: vi.fn(async () => {
        if (state === "applied") {
          const saved = readySettings(true);
          saved.connectors.secureMcp.chatgptApp!.name = "Another";
          latest = { ...latest, configuration: published(saved) };
        }
        if (moved)
          latest = { ...latest, destination: { ...destination } } as never;
        return { id: "i", state, code: null };
      }),
    };
    return p;
  };

  it("sends nothing for the name that is saved already", async () => {
    const p = window_("applied");
    expect(await keepChoice(p, chosen)).toBe(true);
    expect(p.run).not.toHaveBeenCalled();
  });

  it("never saves over a missing assessment", async () => {
    const p = window_("applied");
    const configuration = p.snapshot().configuration;
    if (configuration?.status !== "ready")
      throw new Error("Missing configuration");
    delete configuration.assessment;
    expect(await keepChoice(p, chosen)).toBe(false);
    expect(p.run).not.toHaveBeenCalled();
  });

  it("does not reuse a matching label from a different key", async () => {
    const p = window_("refused");
    const configuration = p.snapshot().configuration;
    if (configuration?.status !== "ready")
      throw new Error("Missing configuration");
    if (!configuration.assessment) throw new Error("Missing assessment");
    delete configuration.assessment.selectedApp;
    expect(await keepChoice(p, chosen)).toBe(false);
    expect(p.run).toHaveBeenCalledOnce();
  });

  it.each([
    ["saved", "applied", false, true],
    ["refused", "refused", false, false],
    ["saved after he left the page", "applied", true, false],
  ] as const)("another name %s", async (_case, state, moved, goes) => {
    const p = window_(state, moved);
    expect(await keepChoice(p, { ...chosen, appName: "Another" })).toBe(goes);
    expect(p.run).toHaveBeenCalledOnce();
    expect(p.saving.mock.calls).toEqual([[true], [false]]);
    expect(p.busy.current).toBe(false);
  });
});
