import path from "node:path";
import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
const source = readFileSync(
  path.resolve("apps/desktop/boot/startup.ts"),
  "utf8",
);

describe("main startup ordering", () => {
  it("keeps the startup steps in order and arms Quit before the first owner", () => {
    const inOrder = (text: string, steps: readonly string[]) => {
      const at = steps.map((step) => {
        const index = text.indexOf(step);
        expect(index, step).toBeGreaterThanOrEqual(0);
        return index;
      });
      expect(at).toEqual([...at].sort((a, b) => a - b));
    };
    inOrder(
      source.slice(source.indexOf("export async function startDesktop(")),
      [
        "quitOnLastWindow(",
        "await app.whenReady();",
        "presentLaunch({",
        "await admitBehindSplash({",
        "armQuit(base, done, startup, admission);\n  quitSignals.ready();",
        "await openConfiguration(",
        "await startOwners(",
        "await recoverChat(",
        "await presentDesktop(",
        "warmBrowser(",
        'cells.quit.tracePhase.set("running");',
        "resumeConnector(",
      ],
    );
    const quit = readFileSync(
      path.resolve("apps/desktop/boot/quit.ts"),
      "utf8",
    );
    const armed = quit.slice(
      quit.indexOf("export function armQuit("),
      quit.indexOf("export function resumeConnector("),
    );
    // The window is followed from before it is first shown.
    inOrder(
      readFileSync(path.resolve("apps/desktop/boot/window/present.ts"), "utf8"),
      ["followMainWindow({", "done.ensureWindow);"],
    );
    // Quit is armed before the window, and signals with it.
    expect(armed).toContain("assembleQuit({");
  });
});
