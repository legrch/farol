import { act } from "react";
import { describe, expect, it, vi } from "vitest";
import type { ProductConfigurationCommand } from "../../apps/desktop/ipc/configuration/contract";
import { deferred } from "./fixture";
import { change, mount, readySettings } from "./setup-fixture";

// The owner's Stop of a connection that is still being made, through the real
// renderer and controller with scripted configuration replies. No tunnel.
const key = "synthetic-key-do-not-retain";

function saved() {
  const value = readySettings();
  value.connectors.secureMcp.runtime = null;
  return value;
}

async function connecting(value = saved()) {
  const h = await mount({ step: "connection", value });
  const answer = deferred<unknown>();
  const stopped = deferred<unknown>();
  h.reply((command) =>
    command.kind === "connector.stop" ? stopped.promise : answer.promise,
  );
  const sent = () =>
    vi
      .mocked(h.f.api.configure)
      .mock.calls.map(([command]) => command as ProductConfigurationCommand)
      .filter((command) => command.kind !== "chatgpt.observe-sign-in");
  const done = () => ({ ok: true, snapshot: h.configuration() });
  const withdrawn = (error = "CONNECTOR_START_FAILED") => {
    const command = sent()[0];
    return {
      ok: false,
      error,
      snapshot: h.configuration(),
      ...(command?.kind === "connector.save-and-connect" &&
      error === "CONNECTOR_START_FAILED"
        ? {
            connectorSetup: {
              kind: command.kind,
              operationId: command.operationId,
              buildId: command.buildId,
              state: "refused",
              stoppedAt: "saved-connection",
              credentials: "not-started",
              connection: "refused",
              code: error,
              externalVerification: "not-proven",
            },
          }
        : {}),
    };
  };
  const actions = () =>
    [
      ...h.host.querySelectorAll<HTMLButtonElement>(
        ".connection-actions button",
      ),
    ].map((button) => button.textContent);
  const gate = () => h.host.querySelector<HTMLElement>(".setup-gate-status")!;
  const kinds = () => sent().map((command) => command.kind);
  // The page's own flow has run to its end.
  const settled = () =>
    vi.waitFor(() => expect(h.button("Connecting…")).toBeUndefined());
  return {
    ...h,
    answer,
    stopped,
    sent,
    kinds,
    settled,
    done,
    withdrawn,
    actions,
    gate,
  };
}

describe("Stop while connecting", () => {
  it("cancels a pending start once and shows the state before it", async () => {
    const h = await connecting();
    expect(h.actions()).toEqual(["Connect"]);
    const before = h.gate().textContent;
    await h.click("Connect");
    expect(h.actions()).toEqual(["Connecting…", "Cancel"]);
    expect(h.button("Cancel")!.disabled).toBe(false);
    await h.click("Cancel");
    expect(h.button("Cancel")!.disabled).toBe(true);
    await h.click("Cancel");
    expect(h.sent()).toEqual([
      expect.objectContaining({ kind: "connector.save-and-connect" }),
      { kind: "connector.stop" },
    ]);
    await act(async () => {
      h.stopped.resolve(h.done());
      h.answer.resolve(h.withdrawn());
    });
    // No health check follows, and nothing is left to repair.
    expect(h.sent()).toHaveLength(2);
    expect(h.actions()).toEqual(["Connect"]);
    expect(h.button("Connect")!.disabled).toBe(false);
    expect(h.gate().textContent).toBe(before);
    expect(h.gate().getAttribute("data-result-state")).toBe("missing");
    const receipt = Object.values(h.c.getSnapshot().intents).find((i) =>
      i.id.startsWith("settings:connector.save-and-connect:"),
    );
    expect(receipt).toMatchObject({ state: "refused", cancelled: true });
    expect(h.c.getSnapshot().intents["settings:connector.stop:"]).toMatchObject(
      { state: "applied" },
    );
    expect(h.host.textContent).not.toContain("could not");
  });

  it("checks nothing where the start had finished before the Stop", async () => {
    const h = await connecting();
    await h.click("Connect");
    await h.click("Cancel");
    await act(async () => {
      h.answer.resolve(h.done());
      h.stopped.resolve(h.done());
    });
    expect(h.sent()).toHaveLength(2);
  });

  it("keeps the failure of a start whose Stop is not confirmed", async () => {
    const h = await connecting();
    await h.click("Connect");
    await h.click("Cancel");
    await act(async () => {
      h.stopped.resolve(h.withdrawn("CONNECTOR_STOP_UNCONFIRMED"));
      h.answer.resolve(h.withdrawn());
    });
    expect(
      Object.values(h.c.getSnapshot().intents).find((i) =>
        i.id.startsWith("settings:connector.save-and-connect:"),
      ),
    ).not.toHaveProperty("cancelled");
    expect(h.gate().getAttribute("data-result-state")).toBe("unknown");
    expect(h.button("Connect")!.disabled).toBe(true);
    expect(h.button("Disconnect")!.disabled).toBe(false);
  });

  it("offers Cancel while the new key is still being written, because the owner's Stop always goes to Go", async () => {
    const value = saved();
    const h = await connecting(value);
    await change(
      h.host.querySelectorAll<HTMLInputElement>(
        ".connection-credentials input",
      )[1]!,
      key,
    );
    await h.click("Connect");
    expect(h.button("Cancel")!.disabled).toBe(false);
    const fenced = structuredClone(value);
    fenced.revision += 1;
    fenced.connectors.secureMcp.generation += 1;
    fenced.setup.connect.outcomeUnknown = true;
    await h.publish(fenced);
    expect(h.button("Cancel")!.disabled).toBe(false);
    await h.click("Cancel");
    expect(h.sent().map((command) => command.kind)).toEqual([
      "connector.save-and-connect",
      "connector.stop",
    ]);
    const command = h.sent()[0]!;
    if (command.kind !== "connector.save-and-connect") throw Error("unsent");
    await act(async () => {
      h.stopped.resolve(h.done());
      h.answer.resolve({
        ...h.withdrawn("AUTHORITY_CHANGE_IN_PROGRESS"),
        connectorSetup: {
          kind: command.kind,
          operationId: command.operationId,
          buildId: command.buildId,
          state: "refused",
          stoppedAt: "connection-admission",
          credentials: "saved",
          connection: "not-started",
          code: "AUTHORITY_CHANGE_IN_PROGRESS",
          externalVerification: "not-proven",
        },
      });
    });
    expect(h.sent()).toHaveLength(2);
  });

  it("keeps a single Connect cancellable through the check", async () => {
    const h = await connecting();
    await h.click("Connect");
    const started = readySettings();
    started.revision += 1;
    await h.publish(started);
    await h.click("Cancel");
    expect(h.kinds()).toEqual(["connector.save-and-connect", "connector.stop"]);
    await act(async () => {
      h.stopped.resolve(h.done());
      h.answer.resolve(h.done());
    });
    expect(h.sent()).toHaveLength(2);
  });

  it("starts nothing after a Stop sent while the helper is looked for", async () => {
    const value = readySettings();
    value.connectors.secureMcp.tunnelClient = null;
    const h = await connecting(value);
    await h.click("Connect");
    await h.click("Cancel");
    const found = readySettings();
    found.revision += 1;
    found.connectors.secureMcp.runtime = null;
    await act(async () => {
      h.stopped.resolve(h.done());
      h.answer.resolve({
        ok: true,
        snapshot: { status: "ready", settings: found },
      });
    });
    await h.settled();
    expect(h.kinds()).toEqual(["connector.save-and-connect", "connector.stop"]);
  });

  it("goes no further than a start whose Stop was refused", async () => {
    const h = await connecting();
    await h.click("Connect");
    await h.click("Cancel");
    await act(async () => {
      h.stopped.resolve(h.withdrawn("AUTHORITY_CHANGE_IN_PROGRESS"));
      h.answer.resolve(h.done());
    });
    await h.settled();
    expect(h.kinds()).toEqual(["connector.save-and-connect", "connector.stop"]);
  });

  it("offers Cancel after the page is opened again", async () => {
    const h = await connecting();
    await h.click("Connect");
    await h.remount();
    expect(h.button("Cancel")!.disabled).toBe(false);
    await h.click("Cancel");
    await act(async () => {
      h.stopped.resolve(h.done());
      h.answer.resolve(h.withdrawn());
    });
    // The flow that was left behind goes no further.
    expect(h.sent()).toHaveLength(2);
  });

  it("stops a repair under way from the attachment page", async () => {
    const value = readySettings();
    const h = await mount({ step: "attachment", value });
    const answer = deferred<unknown>();
    const sent: string[] = [];
    h.reply((command) => {
      sent.push(command.kind);
      return command.kind === "connector.repair"
        ? answer.promise
        : { ok: true, snapshot: h.configuration() };
    });
    expect(h.button("Cancel")).toBeUndefined();
    await act(async () => {
      void h.c.configure(
        { kind: "connector.repair" },
        "settings:connector.repair:",
      );
    });
    await h.click("Cancel");
    await act(async () =>
      answer.resolve({
        ok: false,
        error: "CONNECTOR_START_FAILED",
        snapshot: h.configuration(),
      }),
    );
    expect(sent).toEqual(["connector.repair", "connector.stop"]);
    expect(h.button("Cancel")).toBeUndefined();
    expect(
      h.c.getSnapshot().intents["settings:connector.repair:"],
    ).toMatchObject({ state: "refused", cancelled: true });
  });
});
