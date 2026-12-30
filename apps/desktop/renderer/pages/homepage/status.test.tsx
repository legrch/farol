import { published } from "../../../../../tests/fixtures/steps";
import { afterEach, expect, it, vi } from "vitest";
import { act } from "react";
import { bootstrap, deferred } from "../../../../../tests/renderer/fixture";
import { readySettings } from "../../../../../tests/renderer/setup-fixture";
import { computerSetup } from "../../computer/connection/ready";
import { connectionPresentation } from "../../computer/connection/model";
import { unavailableConnectionStatus } from "../../../ipc/computer/status";
import {
  mount,
  restoredSetup,
  unmount,
  working,
} from "../../../../../tests/renderer/home-fixture";

// DOM + scripted evidence only; no live connection, account or filesystem.
(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;
afterEach(unmount);

it("says why Farol no longer restarts the connection", async () => {
  const settings = readySettings(true);
  settings.setup.journey.dismissed = true;
  settings.connectors.secureMcp!.runtime = null;
  const h = await mount({
    ...working(),
    status: "current",
    runtime: "ready",
    connectionStatus: unavailableConnectionStatus,
    configuration: { ...published(settings), keepsStopping: true },
  });
  expect(h.host.textContent).toContain(
    "Your setup is saved. The connection keeps stopping. Farol tried three times in ten minutes; choose Connect to try again.",
  );
});
it("keeps a completed setup connected without a fresh sign-in check", async () => {
  const value = working();
  const h = await mount({
    ...value,
    setupSignInCheck: null,
    signInObservation: null,
  });
  expect(h.host.textContent).not.toContain("workspace needs attention");
  expect(h.host.textContent).not.toContain("no current confirmed check");
  expect(h.host.textContent).not.toContain("Checking ChatGPT sign-in");
  expect(h.host.querySelector(".home-health-warning")).toBeNull();
  expect(h.host.querySelector(".home-status-card h2")?.textContent).toBe(
    "Connected",
  );
  expect(
    connectionPresentation({ ...h.c.getSnapshot(), ...value }).connected,
  ).toBe(true);
});
it("on-demand local diagnostics use the existing command once and stay fenced while pending", async () => {
  const h = await mount(working());
  const value = working();
  vi.mocked(h.f.api.bootstrap).mockResolvedValue({
    ...bootstrap(),
    configuration: value.configuration as ReturnType<
      typeof bootstrap
    >["configuration"],
  });
  await act(async () => h.c.refresh());
  const result = deferred<unknown>();
  vi.mocked(h.f.api.configure).mockReturnValue(result.promise);
  const details = h.host.querySelector<HTMLDetailsElement>(
    ".home-connection-details",
  )!;
  expect(details.open).toBe(false);
  expect(h.host.querySelector(".home-status-card > button")).toBeNull();
  await act(async () => {
    details.open = true;
  });
  await h.click("Check local connection");
  expect(h.f.api.configure).toHaveBeenCalledExactlyOnceWith({
    kind: "connector.check-health",
  });
  expect(h.host.querySelector(".home-status-card button")?.textContent).toBe(
    "Checking…",
  );
  await act(async () =>
    h.host
      .querySelector<HTMLButtonElement>(".home-status-card button")!
      .click(),
  );
  expect(h.f.api.configure).toHaveBeenCalledTimes(1);
  await act(async () =>
    result.resolve({ ok: true, snapshot: value.configuration }),
  );
  expect(h.host.textContent).toContain("Connection check finished at");
});
it("keeps Connected when the tunnel is live but ChatGPT has not called yet", async () => {
  const value = working();
  if (value.configuration?.status !== "ready")
    throw Error("fixture settings missing");
  value.configuration.settings.connectors.secureMcp.confirmed = null;
  const h = await mount({
    ...value,
    configuration: published(value.configuration.settings),
  });
  expect(h.host.querySelector(".home-status-card h2")?.textContent).toBe(
    "Connected",
  );
  expect(h.host.textContent).toContain("The tunnel is live");
  expect(h.host.textContent).not.toContain("ChatGPT can reach this Mac");
  expect(h.host.textContent).not.toContain("Review connection");
  expect(h.host.textContent).not.toContain("Review ChatGPT connection");
  expect(h.f.api.configure).not.toHaveBeenCalled();
});
it.each(["unobserved", "expired", "fresh"] as const)(
  "does not present retained ChatGPT verification as live without %s transport",
  async (mode) => {
    const h = await mount(working());
    const snapshot = {
      ...h.c.getSnapshot(),
      ...working(),
      connectionStatus: {
        ...unavailableConnectionStatus,
        revision: 1,
        state:
          mode === "unobserved"
            ? ("unobserved" as const)
            : ("recent_transport" as const),
        validUntilMillis:
          mode === "unobserved"
            ? null
            : Date.now() + (mode === "fresh" ? 30_000 : -1),
      },
    };
    expect(computerSetup(snapshot).externalAccessVerified).toBe(true);
    expect(connectionPresentation(snapshot).connected).toBe(true);
    expect(connectionPresentation(snapshot).text).toBe("Connected");
  },
);

it.each(["runtime restart", "new build", "changed folder"])(
  "keeps the app connected after %s",
  async (scenario) => {
    const { value: restored, settings } = restoredSetup();
    const buildId =
      scenario === "new build" ? "f".repeat(64) : bootstrap().build.buildId;
    if (scenario === "changed folder") settings.computer.generation += 1;
    const value = {
      ...restored,
      buildId,
      configuration: published(settings, buildId),
    };
    const h = await mount(value);
    const snapshot = { ...h.c.getSnapshot(), ...value };
    expect(computerSetup(snapshot).externalAccessVerified).toBe(true);
    expect(h.host.textContent).not.toContain("Review ChatGPT connection");
    expect(h.f.api.configure).not.toHaveBeenCalled();
  },
);

it.each(["a different tunnel", "a changed key", "another app chosen"])(
  "does not claim the app for %s while the tunnel stays Connected",
  async (scenario) => {
    const { value: restored, connector, settings } = restoredSetup();
    if (scenario === "a different tunnel")
      connector.confirmed!.tunnelId = "other";
    if (scenario === "a changed key")
      connector.confirmed!.connectorGeneration += 1;
    // Choosing another app takes the record away.
    if (scenario === "another app chosen") connector.confirmed = null;
    const value = { ...restored, configuration: published(settings) };
    const h = await mount(value);
    const presentation = connectionPresentation({
      ...h.c.getSnapshot(),
      ...value,
    });
    expect(presentation.connected).toBe(true);
    expect(presentation.label).toBe("Connected — tunnel is live");
    expect(h.host.textContent).toContain("The tunnel is live");
    expect(h.host.textContent).not.toContain("ChatGPT can reach this Mac");
    expect(h.f.api.configure).not.toHaveBeenCalled();
  },
);

it("keeps a current transport failure visible instead of claiming the app works", async () => {
  const h = await mount({
    ...working(),
    connectionStatus: {
      ...unavailableConnectionStatus,
      state: "unavailable",
      validUntilMillis: Date.now() + 1000,
      detail: "The current connection is unavailable.",
    },
  });
  expect(h.host.textContent).toContain("Connection needs attention");
  expect(h.host.textContent).toContain(
    "The current connection is unavailable.",
  );
  expect(h.host.querySelector(".home-status-card h2")?.textContent).not.toBe(
    "Connected",
  );
  expect(h.host.textContent).not.toContain("ChatGPT can reach this Mac");
  await h.click("Review connection");
  expect(h.c.getSnapshot().destination).toMatchObject({
    area: "setup",
    setupStep: "connection",
  });
  expect(h.f.api.configure).not.toHaveBeenCalled();
});

it.each(["unobserved", "expired"])(
  "keeps a live tunnel Connected when the server poll is %s",
  async (scenario) => {
    const { value: restored } = restoredSetup();
    const value = {
      ...restored,
      connectionStatus:
        scenario === "unobserved"
          ? unavailableConnectionStatus
          : { ...restored.connectionStatus!, validUntilMillis: Date.now() - 1 },
    };
    const h = await mount(value);
    const presentation = connectionPresentation({
      ...h.c.getSnapshot(),
      ...value,
    });
    expect(presentation).toMatchObject({
      connected: true,
      attention: false,
      text: "Connected",
    });
    expect(h.host.querySelector(".home-status-card h2")?.textContent).toBe(
      "Connected",
    );
    expect(h.host.textContent).toContain("ChatGPT can reach this Mac");
    expect(h.host.textContent).not.toContain("Review connection");
    expect(h.f.api.configure).not.toHaveBeenCalled();
  },
);

it.each(["expired", "withdrawn"])(
  "keeps the app confirmed after transport is %s",
  async (state) => {
    const current = working();
    if (current.configuration?.status !== "ready")
      throw Error("fixture settings missing");
    const h = await mount(current);
    expect(
      computerSetup({ ...h.c.getSnapshot(), ...current })
        .externalAccessVerified,
    ).toBe(true);
    expect(h.host.textContent).toContain("ChatGPT can reach this Mac");
    await h.set({
      ...current,
      connectionStatus:
        state === "expired"
          ? { ...current.connectionStatus!, validUntilMillis: Date.now() - 1 }
          : unavailableConnectionStatus,
    });
    expect(h.host.querySelector(".home-status-card h2")?.textContent).toBe(
      "Connected",
    );
    expect(h.host.textContent).toContain("ChatGPT can reach this Mac");
    expect(h.f.api.configure).not.toHaveBeenCalled();
  },
);

// Scripted renderer state only; no app, provider or production profile is used.
it.each(["unobserved", "unavailable", "stopped", "expired"] as const)(
  "keeps a live tunnel green unless transport is %s",
  async (mode) => {
    const restored = restoredSetup();
    const failed = mode === "unavailable" || mode === "stopped";
    const value = {
      ...restored.value,
      connectionStatus: {
        ...unavailableConnectionStatus,
        revision: 1,
        state: mode === "expired" ? ("recent_transport" as const) : mode,
        validUntilMillis: mode === "expired" ? Date.now() - 1 : null,
      },
    };
    const h = await mount(value);
    const presentation = connectionPresentation({
      ...h.c.getSnapshot(),
      ...value,
    });
    expect(presentation.connected).toBe(!failed);
    expect(presentation.attention).toBe(failed);
    expect(presentation.text).toBe(
      failed ? "Connection needs attention" : "Connected",
    );
    expect(h.host.querySelector(".home-status-card h2")?.textContent).toBe(
      failed ? "Connection needs attention" : "Connected",
    );
    expect(
      h.host
        .querySelector(".home-working-mark")
        ?.getAttribute("data-attention"),
    ).toBe(failed ? "true" : null);
    expect(h.host.querySelector(".home-working-mark")?.textContent).toBe(
      failed ? "!" : "✓",
    );
    expect(h.f.api.configure).not.toHaveBeenCalled();
    if (failed) {
      await h.click("Review connection");
      expect(h.c.getSnapshot().destination).toMatchObject({
        area: "setup",
        setupStep: "connection",
      });
      expect(h.f.api.configure).not.toHaveBeenCalled();
    }
  },
);

it("keeps saved Setup checking neutral until current transport is confirmed", async () => {
  const restored = restoredSetup();
  const value = {
    ...restored.value,
    connectionStatus: {
      ...unavailableConnectionStatus,
      state: "unobserved" as const,
      validUntilMillis: null,
    },
  };
  const h = await mount(value);
  const presentation = connectionPresentation({
    ...h.c.getSnapshot(),
    ...value,
    connectionChecking: true,
  });
  expect(presentation).toMatchObject({
    checking: false,
    connected: true,
    attention: false,
    text: "Connected",
  });
});
