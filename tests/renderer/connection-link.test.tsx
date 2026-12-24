import { StrictMode, act, useSyncExternalStore } from "react";
import { createRoot } from "react-dom/client";
import { describe, expect, it } from "vitest";
import cases from "../fixtures/connection-link-cases.json";
import { connectionPresentation } from "../../apps/desktop/renderer/connection-presentation";
import { unavailableConnectionStatus } from "../../apps/desktop/renderer/status";
import { computerSetup } from "../../src/ui/renderer/computer-setup";
import { Home } from "../../src/ui/renderer/home";
import { setupStepCheck } from "../../src/ui/renderer/setup-gate";
import { setupChecklist } from "../../src/ui/renderer/setup-navigation";
import { mount, readySettings } from "./setup-fixture";

// The window's words for each step that tests/engine/link_test.go drives the
// real engine through. Through every one of them the saved runtime stays
// "ready": it is what Farol wants to restore, and "Connected" is said only of a
// runtime that this core observes running.
type Link = "running" | "restoring" | "stopped";

async function window(link: Link) {
  const value = readySettings(true);
  value.setup.journey.dismissed = true;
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

describe("what the window says of a saved ready runtime", () => {
  for (const row of cases) {
    const link = row.link as Link;
    it(`${row.step}: ${row.about}`, async () => {
      const w = await window(link);
      const snapshot = w.c.getSnapshot();
      const running = link === "running";
      expect(connectionPresentation(snapshot).text).toBe(row.says);
      expect(connectionPresentation(snapshot).connected).toBe(running);
      expect(computerSetup(snapshot).localConnectionCurrent).toBe(running);
      expect(computerSetup(snapshot).ready).toBe(running);
      expect(setupStepCheck(snapshot, "connection").allowed).toBe(running);
      // Nor is the app's test a connection over a runtime that does not run.
      expect(setupStepCheck(snapshot, "attachment").allowed).toBe(running);
      expect(
        setupChecklist(snapshot).entries.find(
          (entry) => entry.step === "connection",
        )!.liveState === "verified",
      ).toBe(running);
      // The Connect this Mac page.
      expect(w.host.textContent?.includes("✓ Connected")).toBe(running);
      expect(Boolean(w.button("Disconnect"))).toBe(link !== "stopped");
      expect(Boolean(w.button("Connect"))).toBe(link === "stopped");
      expect(Boolean(w.button("Connecting again…"))).toBe(link === "restoring");
      // Home.
      const titles = [...w.home.querySelectorAll("h2")].map(
        (title) => title.textContent,
      );
      expect(titles.includes("Connected")).toBe(running);
      expect(titles.includes("Not connected")).toBe(link === "stopped");
      expect(titles.includes("Connecting again…")).toBe(link === "restoring");
      expect(Boolean(w.homeButton("Connect"))).toBe(link === "stopped");
      await w.close();
    });
  }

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
