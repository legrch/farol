import { act } from "react";
import { describe, expect, it, vi } from "vitest";
import type { ProductConfigurationCommand } from "../../src/pkg/product-settings/contract";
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
  const withdrawn = (error = "CONNECTOR_START_FAILED") => ({
    ok: false,
    error,
    snapshot: h.configuration(),
  });
  const actions = () =>
    [
      ...h.host.querySelectorAll<HTMLButtonElement>(
        ".connection-actions button",
      ),
    ].map((button) => button.textContent);
  const gate = () => h.host.querySelector<HTMLElement>(".setup-gate-status")!;
  return { ...h, answer, stopped, sent, done, withdrawn, actions, gate };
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
      { kind: "connector.start" },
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
    const receipt = h.c.getSnapshot().intents["settings:connector.start:"];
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
      h.c.getSnapshot().intents["settings:connector.start:"],
    ).not.toHaveProperty("cancelled");
    expect(h.gate().getAttribute("data-result-state")).toBe("unknown");
    expect(h.button("Connect")!.disabled).toBe(true);
  });

  it("enables Cancel once the new key is written, not before", async () => {
    const value = saved();
    const h = await connecting(value);
    await change(
      h.host.querySelectorAll<HTMLInputElement>(
        ".connection-credentials input",
      )[1]!,
      key,
    );
    await h.click("Connect");
    expect(h.button("Cancel")!.disabled).toBe(true);
    const fenced = structuredClone(value);
    fenced.revision += 1;
    fenced.connectors.secureMcp.generation += 1;
    fenced.setup.connect.outcomeUnknown = true;
    await h.publish(fenced);
    expect(h.button("Cancel")!.disabled).toBe(true);
    const written = structuredClone(fenced);
    written.revision += 1;
    written.setup.connect.outcomeUnknown = false;
    await h.publish(written);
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
    expect(h.actions()).toEqual(["Connect"]);
    expect(h.gate().getAttribute("data-result-state")).toBe("missing");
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

  it("stops the repair of a new test from the attachment page", async () => {
    const value = readySettings();
    value.connectors.secureMcp.challenge = null;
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
    await h.click("Prepare new test");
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
