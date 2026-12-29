import { act } from "react";
import { describe, expect, it, vi } from "vitest";
import type { ProductConfigurationCommand } from "../../apps/desktop/ipc/configuration/contract";
import { change, mount, readySettings, selectionId } from "./setup-fixture";

// The folder flow of the window over a scripted engine, which gives back only
// what a folder change ended and nothing after a Disconnect of the owner. The
// engine's own rule is proven in tests/engine.
const scratchId = "44444444-4444-4444-8444-444444444444";
const addedId = "55555555-5555-4555-8555-555555555555";
const lost = Symbol("the engine was replaced");

type Change = "add" | "update" | "remove";

/** Where the flow waits until the test lets it go on. */
type Moment = "stop" | "check" | "start";

async function page(during?: Moment | typeof lost) {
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
  let checks = 0;
  let goOn = () => undefined as void;
  let waiting = false;
  /** The flow waits here once, where this is the moment. */
  const waits = async (moment: Moment) => {
    if (during !== moment || waiting) return;
    waiting = true;
    await new Promise<void>((done) => (goOn = done));
  };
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
            revision: saved.settings.revision,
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
      case "computer.guide-folder": {
        if (saved.settings.connectors.secureMcp.runtime) {
          await waits("stop");
          end("change");
        }
        checks++;
        await waits("check");
        const stoppedByChange = ended === "change";
        if (checks === 1 && during === lost) ended = "";
        if (ended === "change") await waits("start");
        const reconnected = ended === "change";
        if (reconnected) {
          ended = "";
          connects++;
        }
        return {
          ...edits((s) => {
            const folder = s.computer.workspaces.find(
              (w) => w.workspaceId === command.workspaceId,
            )!;
            if (command.access) {
              s.computer.generation++;
              folder.access = command.access;
            }
            for (const w of s.computer.workspaces)
              w.accessCheck = {
                ...s.computer.workspaces[0]!.accessCheck!,
                checkId: crypto.randomUUID(),
                computerGeneration: s.computer.generation,
              };
            s.setup.computer.verified = {
              ...s.setup.computer.verified!,
              workspaceId: command.workspaceId,
              configRevision: s.computer.generation,
            };
            if (reconnected)
              s.connectors.secureMcp.runtime = {
                ...runtime,
                computerGeneration: s.computer.generation,
                runtimeGeneration: String(connects).repeat(64),
              };
          }),
          guide: {
            operationId: command.operationId,
            state: "done",
            reconnected,
            leftStopped: stoppedByChange && during === lost,
          },
        };
      }
      case "connector.stop":
        return end("owner");
      case "connector.save-and-connect": {
        // A fresh click after the guide is the owner's own saved-key Connect.
        const applied = edits((s) => {
          ended = "";
          connects++;
          s.connectors.secureMcp.runtime = {
            ...runtime,
            computerGeneration: s.computer.generation,
            runtimeGeneration: String(connects).repeat(64),
          };
        });
        return {
          ...applied,
          connectorSetup: {
            kind: command.kind,
            operationId: command.operationId,
            buildId: command.buildId,
            state: "completed",
            stoppedAt: "saved-complete",
            credentials: "not-started",
            connection: "connected",
            code: null,
            externalVerification: "not-proven",
          },
        };
      }
      case "connector.start": {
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
  const over = async () => {
    await h.navigate("folders");
    await vi.waitFor(() => {
      expect(checks).toBeGreaterThan(0);
      expect(h.button("+ Add workspace")!.disabled).toBe(false);
    });
  };
  /** The owner goes to the connection and disconnects while the flow waits. */
  const disconnects = async (label = "Disconnect") => {
    await vi.waitFor(() => expect(waiting).toBe(true));
    await h.navigate("connection");
    await vi.waitFor(() => expect(h.button(label)?.disabled).toBe(false));
    await h.click(label);
    await vi.waitFor(() => expect(ended).toBe("owner"));
  };
  const goes = () => act(async () => goOn());
  const reconnects = async () => {
    await h.navigate("connection");
    await vi.waitFor(() => expect(h.button("Connect")?.disabled).toBe(false));
    await h.click("Connect");
    await vi.waitFor(() => expect(connects).toBe(1));
    expect(sent().at(-1)).toMatchObject({
      kind: "connector.save-and-connect",
      runtimeKey: "",
    });
  };
  return {
    ...h,
    press,
    over,
    sent,
    connects: () => connects,
    disconnects,
    goes,
    reconnects,
  };
}

const changes: readonly Change[] = ["add", "update", "remove"];

describe("the connection after a folder change", () => {
  it.each(changes)("comes back once without a click: %s", async (kind) => {
    const h = await page();
    await h.press[kind]();
    await h.over();
    expect(h.connects()).toBe(1);
    expect(h.sent().at(-1)).toMatchObject({ kind: "computer.guide-folder" });
    expect(
      h.sent().filter((c) => c.kind === "computer.guide-folder"),
    ).toHaveLength(1);
    expect(h.sent().some((c) => c.kind === "connector.stop" && !c.resume)).toBe(
      false,
    );
    expect(h.host.textContent).not.toContain("still stopped");
  });

  // Only an update is stopped by the flow itself.
  it.each([
    ["update", "stop"],
    ...changes.map((kind) => [kind, "check"] as const),
    ...changes.map((kind) => [kind, "start"] as const),
  ] as [Change, Moment][])(
    "stays as the owner left it with his Disconnect: %s, during the %s",
    async (kind, moment) => {
      const h = await page(moment);
      await h.press[kind]();
      await h.disconnects();
      await h.goes();
      await h.over();
      expect(h.connects()).toBe(0);
      // His own Disconnect is neither the folder check's nor a failure.
      expect(h.host.textContent).not.toContain("still stopped");
      expect(h.host.textContent).not.toContain("could not");
      await h.reconnects();
    },
  );

  it("offers no Disconnect over a flow that has no connection to give back", async () => {
    const h = await page("check");
    await h.navigate("connection");
    await h.click("Disconnect");
    await h.navigate("folders");
    await h.press.add();
    await vi.waitFor(() =>
      expect(h.sent().at(-1)?.kind).toBe("computer.guide-folder"),
    );
    await h.navigate("connection");
    expect(h.button("Disconnect")).toBeUndefined();
    await h.goes();
    await h.over();
    expect(h.connects()).toBe(0);
  });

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
    let pick = () => undefined as void;
    h.reply(async (command) => {
      if (command.kind === "computer.choose-workspace")
        await new Promise<void>((done) => (pick = done));
      return answer(command) as never;
    });
    await h.press.add();
    await h.navigate("connection");
    await h.click("Disconnect");
    await act(async () => pick());
    await h.navigate("folders");
    await vi.waitFor(() =>
      expect(h.button("+ Add workspace")!.disabled).toBe(false),
    );
    expect(h.connects()).toBe(0);
    expect(h.host.textContent).not.toContain("still stopped");
    await h.reconnects();
  });

  it("says nothing of the check where that failed after his Disconnect", async () => {
    const h = await page("check");
    const answer = vi.mocked(h.f.api.configure).getMockImplementation()!;
    h.reply(async (command) => {
      const made = await answer(command);
      return command.kind === "computer.guide-folder"
        ? {
            ok: false,
            error: "WORKSPACE_NOT_FOUND",
            snapshot: h.configuration(),
          }
        : (made as never);
    });
    await h.press.update();
    await h.disconnects();
    await h.goes();
    await h.over();
    expect(h.sent().some(({ kind }) => kind === "connector.start")).toBe(false);
    expect(h.host.textContent).not.toContain("still stopped");
  });

  it("is settled by his Disconnect where the end of the flow's Stop is unknown", async () => {
    const h = await page();
    const answer = vi.mocked(h.f.api.configure).getMockImplementation()!;
    h.reply(async (command) =>
      command.kind === "computer.guide-folder"
        ? {
            ok: false,
            error: "CONNECTOR_STOP_UNCONFIRMED",
            guide: {
              operationId: command.operationId,
              state: "unknown",
              step: "stop",
              leftStopped: false,
              reconnected: false,
            },
            snapshot: h.configuration(),
          }
        : (answer(command) as never),
    );
    await h.press.update();
    const flows = "settings:connector.stop:folders";
    await vi.waitFor(() =>
      expect(h.c.getSnapshot().intents[flows]?.state).toBe("unknown"),
    );
    await h.navigate("connection");
    expect(h.host.textContent).toContain(
      "Farol could not confirm that the connection stopped.",
    );
    await h.click("Disconnect");
    await vi.waitFor(() =>
      expect(h.c.getSnapshot().intents[flows]).toBeUndefined(),
    );
    await h.reconnects();
  });
});
