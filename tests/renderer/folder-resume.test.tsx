import { act } from "react";
import { describe, expect, it, vi } from "vitest";
import type { ProductConfigurationCommand } from "../../src/pkg/product-settings/contract";
import { change, mount, readySettings, selectionId } from "./setup-fixture";

// The folder flow of the window over a scripted engine, which gives back only
// what a folder change ended and nothing after a Disconnect of the owner. The
// engine's own rule is proven in tests/engine.
const scratchId = "44444444-4444-4444-8444-444444444444";
const addedId = "55555555-5555-4555-8555-555555555555";
const lost = Symbol("the engine was replaced");

type Change = "add" | "update" | "remove";

async function page(during?: "disconnect" | typeof lost) {
  const value = readySettings();
  value.computer.workspaces.push({
    ...structuredClone(value.computer.workspaces[0]!),
    workspaceId: scratchId,
    root: "/approved/scratch",
    label: "Scratch",
  });
  const h = await mount({ step: "folders", value });
  let saved = h.configuration();
  const runtime = saved.settings.connectors.secureMcp.runtime!;
  let connects = 0;
  // What the engine remembers: who ended its last live connection.
  let ended: "" | "change" | "owner" = "";
  const edits = (edit: (settings: typeof saved.settings) => void) => {
    const settings = structuredClone(saved.settings);
    settings.revision += 1;
    edit(settings);
    saved = { status: "ready" as const, settings };
    return { ok: true as const, snapshot: saved };
  };
  const end = (by: "change" | "owner") =>
    edits((s) => {
      if (s.connectors.secureMcp.runtime !== null && ended !== "owner")
        ended = by;
      if (by === "owner") ended = by;
      s.connectors.secureMcp.runtime = null;
      s.connectors.secureMcp.challenge = null;
    });
  const disconnect = () =>
    h.c.configure({ kind: "connector.stop" }, "settings:connector.stop:");
  let checks = 0;
  h.reply(async (command: ProductConfigurationCommand) => {
    switch (command.kind) {
      case "computer.choose-workspace":
        return {
          ok: true,
          snapshot: saved,
          evidence: {
            kind: "computer.workspace-pick",
            selectionId,
          },
        };
      case "computer.add-workspace":
        end("change");
        return {
          ...edits((s) => {
            s.computer.generation += 1;
            s.computer.workspaces.push({
              ...structuredClone(s.computer.workspaces[0]!),
              workspaceId: addedId,
              root: "/approved/added",
              label: "Added",
              accessCheck: null,
            });
          }),
          evidence: {
            kind: "computer.workspace-selection",
            workspaceId: addedId,
          },
        };
      case "computer.remove-workspace":
        end("change");
        return edits((s) => {
          s.computer.generation += 1;
          s.computer.workspaces = s.computer.workspaces.filter(
            (w) => w.workspaceId !== command.workspaceId,
          );
        });
      case "computer.update-access":
        end("change");
        return edits((s) => {
          s.computer.generation += 1;
          s.computer.workspaces.find(
            (w) => w.workspaceId === command.workspaceId,
          )!.access = command.access;
        });
      case "computer.verify-workspace":
      case "computer.check-folder":
        checks += 1;
        if (checks === 1 && during === "disconnect") void disconnect();
        if (checks === 1 && during === lost) ended = "";
        return edits((s) => {
          const folder = s.computer.workspaces.find(
            (w) => w.workspaceId === command.workspaceId,
          )!;
          folder.accessCheck = {
            ...s.computer.workspaces[0]!.accessCheck!,
            checkId: command.checkId!,
            computerGeneration: s.computer.generation,
          };
          s.setup.computer.verified = {
            ...s.setup.computer.verified!,
            workspaceId: command.workspaceId,
            configRevision: s.computer.generation,
          };
        });
      case "connector.stop":
        return end("resume" in command ? "change" : "owner");
      case "connector.start": {
        if ("resume" in command) {
          if (ended !== "change")
            return {
              ok: false,
              error:
                ended === "owner"
                  ? "CONNECTOR_STOPPED_BY_OWNER"
                  : "CONNECTOR_START_FAILED",
              snapshot: saved,
            };
        }
        ended = "";
        connects += 1;
        return edits((s) => {
          s.connectors.secureMcp.runtime = {
            ...runtime,
            computerGeneration: s.computer.generation,
            runtimeGeneration: String(connects).repeat(64),
          };
        });
      }
      default:
        return { ok: true, snapshot: saved };
    }
  });
  const sent = () =>
    vi
      .mocked(h.f.api.configure)
      .mock.calls.map(([command]) => command as ProductConfigurationCommand);
  const press: Record<Change, () => Promise<void>> = {
    add: () => h.click("+ Add workspace"),
    remove: () => h.click("Remove scratch"),
    update: async () => {
      const access = h.host.querySelector<HTMLSelectElement>(
        'select[aria-label="Access for scratch"]',
      )!;
      await change(access, "write");
    },
  };
  /** The flow ended: its buttons are free again. */
  const over = () =>
    vi.waitFor(() => {
      expect(checks).toBeGreaterThan(0);
      expect(sent().at(-1)?.kind).toBe("connector.start");
      expect(h.button("+ Add workspace")!.disabled).toBe(false);
    });
  return { ...h, press, over, sent, connects: () => connects, disconnect };
}

const changes: readonly Change[] = ["add", "update", "remove"];

describe("the connection after a folder change", () => {
  it.each(changes)("comes back once without a click: %s", async (kind) => {
    const h = await page();
    await h.press[kind]();
    await h.over();
    expect(h.connects()).toBe(1);
    expect(h.sent().at(-1)).toEqual({ kind: "connector.start", resume: true });
    expect(h.host.textContent).not.toContain("still stopped");
  });

  it.each(changes)(
    "stays as the owner left it with a Disconnect during the check: %s",
    async (kind) => {
      const h = await page("disconnect");
      await h.press[kind]();
      await h.over();
      expect(h.connects()).toBe(0);
      // His own Disconnect is neither the folder check's nor a failure.
      expect(h.host.textContent).not.toContain("still stopped");
      expect(h.host.textContent).not.toContain("could not");
      await act(async () => {
        await h.c.configure(
          { kind: "connector.start" },
          "settings:connector.start:",
        );
      });
      expect(h.connects()).toBe(1);
    },
  );

  it.each(changes)(
    "is offered where the engine was replaced during the check: %s",
    async (kind) => {
      const h = await page(lost);
      await h.press[kind]();
      await h.over();
      expect(h.connects()).toBe(0);
      expect(h.host.textContent).toContain(
        "The connection to this Mac was stopped for the folder check and is still stopped.",
      );
      await h.click("Connect");
      expect(h.sent().at(-1)).toEqual({ kind: "connector.start" });
      expect(h.connects()).toBe(1);
    },
  );

  it("stays as the owner left it with a Disconnect while the picker is open", async () => {
    const h = await page();
    const answer = vi.mocked(h.f.api.configure).getMockImplementation()!;
    h.reply(async (command) => {
      if (command.kind === "computer.choose-workspace") await h.disconnect();
      return answer(command) as never;
    });
    await h.press.add();
    await vi.waitFor(() =>
      expect(h.button("+ Add workspace")!.disabled).toBe(false),
    );
    expect(h.connects()).toBe(0);
    expect(h.host.textContent).not.toContain("still stopped");
  });

  it("says nothing of the check where that failed after his Disconnect", async () => {
    const h = await page();
    const answer = vi.mocked(h.f.api.configure).getMockImplementation()!;
    h.reply(async (command) => {
      if (command.kind !== "computer.verify-workspace")
        return answer(command) as never;
      await h.disconnect();
      return {
        ok: false,
        error: "WORKSPACE_NOT_FOUND",
        snapshot: h.configuration(),
      };
    });
    await h.press.update();
    await vi.waitFor(() =>
      expect(h.button("+ Add workspace")!.disabled).toBe(false),
    );
    expect(h.sent().some(({ kind }) => kind === "connector.start")).toBe(false);
    expect(h.host.textContent).not.toContain("still stopped");
  });
});
