import { afterEach, expect, it, vi } from "vitest";
import { act } from "react";
import { WindowController } from "../../window/controller";
import type { ActivityEntry } from "../../computer/activity/entry";
import type { WindowSnapshot } from "../../contract/snapshot";
import { fixture } from "../../../../../tests/renderer/fixture";
import { connectionPresentation } from "../../computer/connection/model";
import { unavailableConnectionStatus } from "../../../ipc/computer/status";
import {
  event,
  mount,
  unmount,
  working,
} from "../../../../../tests/renderer/home-fixture";

// DOM + scripted evidence only; no live connection, account or filesystem.
(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;
afterEach(unmount);

it("keeps an existing current connection visible while a new verification is in flight", async () => {
  const f = fixture();
  const c = new WindowController(f.api);
  await c.start();
  const snapshot = { ...c.getSnapshot(), ...working() };
  const pending = {
    id: `settings:connector.verify-app:${"a".repeat(64)}`,
    state: "pending" as const,
    code: null,
    inFlight: true as const,
  };
  expect(connectionPresentation(snapshot, [pending]).text).toBe("Connected");
  expect(
    connectionPresentation({ ...snapshot, connectionChecking: true }, [pending])
      .text,
  ).toBe("Connected");
  expect(
    connectionPresentation({ ...snapshot, connectionChecking: true }).text,
  ).toBe("Connected");
  expect(
    connectionPresentation({ ...snapshot, runtime: "starting" }, [pending])
      .text,
  ).not.toBe("Connected");
  const transport = unavailableConnectionStatus;
  expect(
    connectionPresentation(
      {
        ...snapshot,
        connectionStatus: {
          ...transport,
          state: "unavailable",
          validUntilMillis: Date.now() + 1000,
        },
      },
      [pending],
    ).text,
  ).not.toBe("Connected");
  c.dispose();
});
it("shows calm startup progress instead of a premature connection warning", async () => {
  const h = await mount({ ...working(), runtime: "starting" });
  expect(
    h.host.querySelector('[role="status"][aria-busy="true"]')?.textContent,
  ).toContain("Starting Farol");
  expect(h.host.querySelector(".home-health-warning")).toBeNull();
  expect(h.host.querySelector(".home-status-card h2")?.textContent).not.toBe(
    "Connected",
  );
  await h.set({ ...working(), runtime: "ready", status: "stale" });
  expect(h.host.querySelector(".home-health-warning")).not.toBeNull();
});

it("keeps host startup work calm through unavailable journal reads and transient sign-in samples", async () => {
  const saved = working();
  const unknown: ActivityEntry = {
    ...event("historical-command", 1),
    kind: "computer_shell_start",
    outcome: "unknown",
    phase: "outcome_unknown",
  };
  const checking: Partial<WindowSnapshot> = {
    ...saved,
    connectionChecking: true,
    activity: [unknown],
    activityDiagnostics: { corruptLines: 0, writeFailures: 1 },
    signInObservation: {
      ...saved.signInObservation!,
      pending: false,
      state: "unknown",
    },
  };
  const h = await mount(checking);
  expect(
    h.host.querySelector('[role="status"][aria-busy="true"]'),
  ).toBeTruthy();
  expect(h.host.textContent).not.toContain("needs attention");
  expect(h.host.textContent).not.toContain("could not read");
  await h.set({
    ...checking,
    activityDiagnostics: { corruptLines: 0, writeFailures: 0 },
  });
  expect(h.host.querySelector('[aria-busy="true"]')).toBeTruthy();
  await h.set({ ...saved, connectionChecking: false, activity: [unknown] });
  expect(h.host.querySelector(".home-status-card h2")?.textContent).toBe(
    "Connected",
  );
  expect(h.host.querySelector('[aria-busy="true"]')).toBeNull();
  expect(unknown.outcome).toBe("unknown");
  expect(h.f.api.configure).not.toHaveBeenCalled();
});

it("does not turn an unread sign-in into attention after the connection check settles", async () => {
  const saved = working();
  const value: Partial<WindowSnapshot> = {
    ...saved,
    connectionChecking: true,
    signInObservation: {
      ...saved.signInObservation!,
      state: "unknown",
      pending: false,
    },
  };
  const h = await mount(value);
  expect(h.host.textContent).not.toContain("needs attention");
  await h.set({ ...value, connectionChecking: false });
  expect(h.host.querySelector(".home-status-card h2")?.textContent).toBe(
    "Connected",
  );
  expect(h.host.textContent).not.toContain("needs attention");
  expect(h.host.textContent).not.toContain("no current confirmed check");
  expect(h.host.querySelector('[aria-busy="true"]')).toBeNull();
});

it("keeps a long startup check honest without cancelling or repeating it", async () => {
  vi.useFakeTimers();
  const value = { ...working(), connectionChecking: true };
  const h = await mount(value);
  expect(
    h.host.querySelector(".home-connection-progress")?.textContent,
  ).toContain("Checking connection");
  await act(async () => {
    await vi.advanceTimersByTimeAsync(30_000);
  });
  expect(
    h.host.querySelector(".home-connection-progress")?.textContent,
  ).toContain("Taking longer than expected");
  expect(
    h.host.querySelector(".home-connection-progress")?.textContent,
  ).toContain("still in progress");
  expect(h.f.api.configure).not.toHaveBeenCalled();
  await h.set({ ...value, connectionChecking: false });
  expect(h.host.querySelector(".home-connection-progress")).toBeNull();
  expect(h.f.api.configure).not.toHaveBeenCalled();
  vi.useRealTimers();
});

it("shows automatic ChatGPT check progress and reveals the same browser without another test", async () => {
  const value = working();
  const pending: ActivityEntry = {
    ...event("automatic-check", 10),
    kind: "connector.verify-app",
    outcome: "pending",
    source: "Setup",
    phase: "pending",
    inFlight: true,
    lifecycle: { id: crypto.randomUUID(), phase: "started" },
  };
  const h = await mount({
    ...value,
    setupSignInCheck: null,
    activity: [pending],
  });
  expect(h.host.querySelector(".home-health-warning")).toBeNull();
  expect(
    h.host.querySelector(".home-connection-progress")?.textContent,
  ).toContain("Checking ChatGPT connection");
  await h.click("View check");
  expect(h.c.getSnapshot().destination.area).toBe("chatgpt");
  expect(h.f.api.configure).toHaveBeenCalledExactlyOnceWith({
    kind: "chatgpt.present-browser",
  });
  await h.set({
    ...value,
    activity: [
      {
        ...event("settled-check", 11),
        kind: "connector.verify-app",
        outcome: "refused",
        code: "CONNECTOR_APP_VERIFICATION_NOT_READY",
      },
    ],
    setupSignInCheck: null,
  });
  expect(h.host.querySelector(".home-connection-progress")).toBeNull();
  expect(h.host.querySelector(".home-health-warning")).toBeNull();
  expect(h.host.textContent).not.toContain("no current confirmed check");
});
