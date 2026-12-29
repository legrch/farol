import { describe, expect, it, vi } from "vitest";
import { unresolvedActions } from "../../apps/desktop/renderer/command/controls/unresolved";
import { commandAllowed } from "../../apps/desktop/renderer/command/admission/allowed";
import { WindowController } from "../../apps/desktop/renderer/window/controller";
import { bootstrap, fixture } from "./fixture";

// A write of the general settings that nobody confirmed holds every other
// command until the saved value has been read again. No control of the window
// sends this command today; it is driven through the window's own facade.
const id = "settings:general.update:";
const write = {
  kind: "general.update",
  openAtLaunch: "home",
  sidebarDefault: "full",
  activityDetail: "summary",
} as const;
const others = [
  "general.update",
  "connector.start",
  "computer.choose-workspace",
  "chatgpt.open-sign-in",
] as const;

describe.each([
  ["a lost reply", null],
  ["a write that failed at an unknown point", "SETTINGS_WRITE_FAILED"],
])("the general settings after %s", (_name, error) => {
  async function unconfirmed() {
    const f = fixture();
    const c = new WindowController(f.api);
    await c.start();
    const allowed = () =>
      others.map((kind) => commandAllowed(c.getSnapshot(), kind));
    expect(allowed()).toEqual(others.map(() => true));
    if (error)
      vi.mocked(f.api.configure).mockResolvedValue({
        ok: false,
        error,
        snapshot: bootstrap().configuration,
      } as never);
    else vi.mocked(f.api.configure).mockRejectedValue(new Error("reply lost"));
    await c.configure(write, id);
    expect(allowed()).toEqual(others.map(() => false));
    return { f, c, allowed };
  }

  it("holds every command until the saved value is read, and repeats nothing", async () => {
    const { f, c, allowed } = await unconfirmed();
    const outcome = c.getSnapshot().intents[id]!.state;
    await c.refresh();
    expect(allowed()).toEqual(others.map(() => true));
    expect(c.getSnapshot().intents[id]?.state).toBe(outcome);
    expect(unresolvedActions(c.getSnapshot())).toEqual([]);
    expect(f.api.configure).toHaveBeenCalledTimes(1);
    // The owner's own next change is a new one.
    await c.configure(write, id);
    expect(f.api.configure).toHaveBeenCalledTimes(2);
    c.dispose();
  });

  it("stays held over a read that may predate the write", async () => {
    const { f, c, allowed } = await unconfirmed();
    // Main could not read behind what is under way.
    vi.mocked(f.api.bootstrap).mockResolvedValueOnce({
      ...bootstrap(),
      settled: false,
    });
    await c.refresh();
    expect(f.api.bootstrap).toHaveBeenLastCalledWith(true);
    expect(allowed()).toEqual(others.map(() => false));
    expect(c.getSnapshot().intents[id]).not.toHaveProperty("savedValueRead");
    await c.refresh();
    expect(allowed()).toEqual(others.map(() => true));
    // With nothing to answer, a read waits for nothing.
    await c.refresh();
    expect(vi.mocked(f.api.bootstrap).mock.lastCall).toEqual([]);
    c.dispose();
  });

  it("stays held over a read that did not come back", async () => {
    const { f, c, allowed } = await unconfirmed();
    vi.mocked(f.api.bootstrap).mockRejectedValueOnce(new Error("core lost"));
    await c.refresh();
    expect(allowed()).toEqual(others.map(() => false));
    expect(c.getSnapshot().intents[id]).not.toHaveProperty("savedValueRead");
    await c.refresh();
    expect(allowed()).toEqual(others.map(() => true));
    c.dispose();
  });
});

describe("a write nobody confirmed", () => {
  it.each([
    ["computer.rename", { kind: "computer.rename", name: "Another" }, true],
    [
      "connector.save-and-connect",
      {
        kind: "connector.save-and-connect",
        revision: 1,
        computerId: "00000000-0000-4000-8000-000000000001",
        operationId: "11111111-1111-4111-8111-111111111111",
        buildId: bootstrap().build.buildId,
        tunnelId: "tunnel_ui_fixture",
        runtimeKey: "fixture-runtime-key-000000000000",
      },
      false,
    ],
  ] as const)(
    "of %s frees the window after a read: %#",
    async (kind, command, freed) => {
      const f = fixture();
      const c = new WindowController(f.api);
      await c.start();
      vi.mocked(f.api.configure).mockRejectedValue(new Error("reply lost"));
      await c.configure(command, `settings:${kind}:`);
      const allowed = () =>
        commandAllowed(c.getSnapshot(), "computer.choose-workspace");
      expect(allowed()).toBe(false);
      await c.refresh();
      expect(allowed()).toBe(freed);
      expect(f.api.configure).toHaveBeenCalledTimes(1);
      c.dispose();
    },
  );
});
