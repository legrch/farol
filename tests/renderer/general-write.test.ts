import { describe, expect, it, vi } from "vitest";
import { unresolvedActions } from "../../apps/desktop/renderer/actions";
import type { ProductConfigurationCommand } from "../../src/pkg/product-settings/contract";
import { ProductConfigurationCommandSchema } from "../../src/pkg/product-settings/contract";
import {
  answeredByRead,
  commandAllowed,
} from "../../src/ui/renderer/command-eligibility";
import { WindowController } from "../../src/ui/renderer/controller";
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

// Every command: whether a read of the saved settings answers a write of it
// that nobody confirmed, because what it left is in them.
const answers: Record<ProductConfigurationCommand["kind"], "read" | "held"> = {
  "general.update": "read",
  "chatgpt.open-sign-in": "held",
  "chatgpt.open-browser": "held",
  "chatgpt.present-browser": "held",
  "chatgpt.observe-sign-in": "held",
  "chatgpt.toggle-sidebar": "held",
  "onboarding.open-help": "held",
  "chatgpt.verify": "held",
  "chatgpt.sign-in-return": "held",
  "chatgpt.verification-return": "held",
  "chatgpt.reset-conversation": "held",
  "support.export": "held",
  "host.select-codex": "read",
  "host.discover-codex": "held",
  "host.select-discovered-codex": "read",
  "host.verify-codex": "read",
  "host.refresh-codex-task-models": "held",
  "host.configure-codex-tasks": "read",
  "host.clear-codex-tasks": "read",
  "host.remove-codex": "read",
  "host.run-codex-smoke": "held",
  "host.run-codex-agent-check": "held",
  "host.run-route-b-check": "held",
  "connector.select-client": "read",
  "connector.discover-client": "held",
  "connector.select-discovered-client": "read",
  "connector.configure": "held",
  "connector.save-and-connect": "held",
  "connector.start": "held",
  "connector.repair": "held",
  "connector.stop": "held",
  "connector.check-attachment": "held",
  "connector.check-health": "held",
  "connector.verify-app": "held",
  "connector.test-connection": "held",
  "connector.verify-separate-app": "held",
  "connector.select-chatgpt-app": "read",
  "chatgpt.prepare-attachment-task": "held",
  "chatgpt.recover-task-result": "held",
  "chatgpt.run-deep-test": "held",
  "chatgpt.deep-test-status": "held",
  "chatgpt.ack-deep-test": "held",
  "chatgpt.inspect-chat-account": "held",
  "chatgpt.start-conversation": "held",
  "chatgpt.ack-task-result": "held",
  "chatgpt.submit-attachment-task": "held",
  "chatgpt.cancel-attachment-task": "held",
  "chatgpt.prepare-readonly-task": "held",
  "chatgpt.submit-readonly-task": "held",
  "chatgpt.observe-readonly-conversation": "held",
  "chatgpt.ack-readonly-conversation": "held",
  "chatgpt.follow-readonly-conversation": "held",
  "chatgpt.inspect-readonly-account": "held",
  "chatgpt.approve-readonly-account": "held",
  "chatgpt.cancel-readonly-task": "held",
  "computer.rename": "read",
  "computer.choose-workspace": "held",
  "computer.add-workspace": "read",
  "computer.remove-workspace": "read",
  "computer.update-exclusions": "read",
  "computer.update-access": "read",
  "computer.update-git-history": "read",
  "computer.update-commands": "read",
  "computer.update-file-policy": "read",
  "computer.check-folder": "held",
  "computer.verify-workspace": "held",
  "computer.list-workspace": "held",
  "computer.search-workspace": "held",
  "computer.run-git-status": "held",
  "computer.run-git-head": "held",
  "computer.prepare-workspace-edit": "held",
  "computer.apply-workspace-edit": "held",
  "computer.cancel-workspace-edit": "held",
  "computer.observe-workspace-edit": "held",
  "computer.ack-workspace-edit": "held",
  "setup.progress": "read",
  "model.status": "held",
  "model.preview": "held",
  "model.apply": "held",
  "model.rollback": "held",
  "model.rotate-token": "held",
};

describe("a write nobody confirmed", () => {
  it("is classified for every command there is", () => {
    expect(Object.keys(answers).sort()).toEqual(
      ProductConfigurationCommandSchema.options
        .map((option) => option.shape.kind.value)
        .sort(),
    );
  });

  it.each(Object.entries(answers))(
    "of %s is %s after a read",
    (kind, answer) => {
      for (const code of [
        "SETTINGS_WRITE_FAILED",
        "CONFIGURATION_OUTCOME_UNKNOWN",
      ])
        expect(
          answeredByRead({ id: `settings:${kind}:`, state: "unknown", code }),
          code,
        ).toBe(answer === "read");
    },
  );

  it("of a stop is answered by no read, whatever else is", () => {
    for (const code of ["CONNECTOR_STOP_UNCONFIRMED", "SETTINGS_WRITE_FAILED"])
      expect(
        answeredByRead({
          id: "settings:connector.stop:",
          state: "unknown",
          code,
        }),
      ).toBe(false);
  });

  it.each([
    ["computer.rename", { kind: "computer.rename", name: "Another" }, true],
    [
      "connector.configure",
      {
        kind: "connector.configure",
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
