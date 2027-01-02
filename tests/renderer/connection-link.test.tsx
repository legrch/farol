import { StrictMode, act, useSyncExternalStore } from "react";
import { createRoot } from "react-dom/client";
import { describe, expect, it } from "vitest";
import cases from "../fixtures/connection-link-cases.json";
import type { ConnectionSeen } from "../../apps/desktop/engine/bridge/computer/connection";
import { connectionRuntime } from "../../apps/desktop/computer/connector/status/projection";
import { connectionPresentation } from "../../apps/desktop/renderer/computer/connection/model";
import { unavailableConnectionStatus } from "../../apps/desktop/ipc/computer/status";
import { computerSetup } from "../../apps/desktop/renderer/computer/connection/ready";
import { Home } from "../../apps/desktop/renderer/pages/homepage/Home";
import { setupStepCheck } from "../../apps/desktop/renderer/pages/setup/gate";
import { setupChecklist } from "../../apps/desktop/renderer/pages/setup/checklist";
import { mount, readySettings } from "./setup-fixture";

// The window's words for each step that tests/engine/link_test.go drives the
// real engine through, over what that engine saved and observed there. A saved
// "ready" runtime is what Farol wants to restore, a start clears it before it
// starts, and "Connected" is said only of a runtime observed running.
type Link = ReturnType<typeof connectionRuntime>;

async function window(link: Link, saved: string | null = "ready") {
  const value = readySettings(true);
  value.setup.journey.dismissed = true;
  if (saved === null) value.connectors.secureMcp.runtime = null;
  const h = await mount({
    step: "connection",
    value,
    connectionRuntime: link,
    connectionStatus:
      link === "running"
        ? {
            ...unavailableConnectionStatus,
            revision: 1,
            state: "recent_transport",
            validUntilMillis: Date.now() + 30_000,
            attention: false,
          }
        : { ...unavailableConnectionStatus, revision: 1 },
  });
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  function View() {
    const snapshot = useSyncExternalStore(h.c.subscribe, h.c.getSnapshot);
    return <Home snapshot={snapshot} facade={h.c} />;
  }
  await act(async () =>
    root.render(
      <StrictMode>
        <View />
      </StrictMode>,
    ),
  );
  const homeButton = (label: string) =>
    [...host.querySelectorAll("button")].find(
      (button) => button.textContent?.trim() === label,
    );
  return {
    ...h,
    home: host,
    homeButton,
    async close() {
      await act(async () => root.unmount());
      host.remove();
    },
  };
}

describe("what the window says of the connection", () => {
  for (const row of cases) {
    it(`${row.step}: ${row.about}`, async () => {
      // As the desktop derives it from what Go shows.
      const link = connectionRuntime(
        {
          backendAvailable: true,
          connection: { seen: row.observed as ConnectionSeen },
        },
        row.startupChecking,
      );
      const w = await window(link, row.saved);
      const snapshot = w.c.getSnapshot();
      const running = row.link === "running";
      const again = row.says === "Connecting again…";
      expect(connectionPresentation(snapshot).text).toBe(row.says);
      expect(connectionPresentation(snapshot).connected).toBe(running);
      expect(computerSetup(snapshot).localConnectionCurrent).toBe(running);
      expect(computerSetup(snapshot).ready).toBe(running);
      expect(setupStepCheck(snapshot, "connection").allowed).toBe(running);
      // Nor is the app's test a connection over a runtime that does not run.
      expect(setupStepCheck(snapshot, "attachment").allowed).toBe(running);
      expect(
        setupStepCheck(snapshot, "connection").cause ===
          "Farol is connecting again.",
      ).toBe(again);
      expect(
        setupChecklist(snapshot).entries.find(
          (entry) => entry.step === "connection",
        )!.liveState === "verified",
      ).toBe(running);
      // The Connect this Mac page.
      expect(w.host.textContent?.includes("✓ Connected")).toBe(running);
      expect(Boolean(w.button("Disconnect"))).toBe(row.disconnect);
      expect(Boolean(w.button("Connect"))).toBe(!running && !again);
      expect(Boolean(w.button("Connecting again…"))).toBe(again);
      // Nothing is asked of the owner while Farol connects again.
      if (again)
        expect(w.host.textContent).not.toContain(
          "Enter your tunnel ID and key",
        );
      // Home.
      const titles = [...w.home.querySelectorAll("h2")].map(
        (title) => title.textContent,
      );
      expect(titles.includes("Connected")).toBe(running);
      expect(titles.includes("Not connected")).toBe(
        row.says === "Not connected",
      );
      expect(titles.includes("Connecting again…")).toBe(again);
      expect(Boolean(w.homeButton("Connect"))).toBe(
        row.says === "Not connected",
      );
      await w.close();
    });
  }

  it("stops a resume that has cleared what was saved", async () => {
    const w = await window("resuming", null);
    const sent: string[] = [];
    w.reply((command) => {
      sent.push(command.kind);
      return { ok: true, snapshot: w.configuration() };
    });
    await act(async () => w.button("Disconnect")!.click());
    expect(sent).toContain("connector.stop");
    await w.close();
  });

  it("connects from Home in one step, by a repair of what was saved", async () => {
    const w = await window("stopped");
    const sent: string[] = [];
    w.reply((command) => {
      sent.push(command.kind);
      return { ok: true, snapshot: w.configuration() };
    });
    await act(async () => w.homeButton("Connect")!.click());
    expect(sent).toContain("connector.repair");
    await w.close();
  });
});
