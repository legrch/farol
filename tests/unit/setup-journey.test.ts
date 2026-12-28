import { describe, expect, it } from "vitest";
import fs from "node:fs";
import { initialSetupPresentation } from "../../apps/desktop/ipc/configuration/entry";
import { startupEntry } from "../../apps/desktop/shell/entry";

describe("persisted startup entry", () => {
  const guarded = (value: Record<string, unknown>): unknown =>
    new Proxy(value, {
      get(target, field) {
        if (typeof field !== "string" || !(field in target))
          throw new Error(`Unexpected startup signal: ${String(field)}`);
        const result = target[field];
        return result !== null && typeof result === "object"
          ? guarded(result as Record<string, unknown>)
          : result;
      },
    });

  it.each([
    [false, true, "computer"],
    [true, true, "activity"],
    [true, false, "activity"],
    [null, false, "computer"],
  ] as const)(
    "main: dismissed=%s, attachment=%s opens %s",
    (dismissed, attachment, section) => {
      const initialSettings =
        dismissed === null
          ? null
          : {
              setup: { journey: { dismissed, currentStep: "verify" } },
              general: { openAtLaunch: "activity", sidebarDefault: "full" },
              connectors: {
                secureMcp: {
                  lastVerifiedAttachment: attachment
                    ? { verified: true }
                    : null,
                },
              },
            };
      const text = fs.readFileSync(
        new URL("../../apps/desktop/boot/present.ts", import.meta.url),
        "utf8",
      );
      // The presentation step hands the entry its saved settings and the whole
      // result to the one function that assigns all three.
      expect([...text.matchAll(/startupEntry\(\{/gu)]).toHaveLength(1);
      expect(text).toMatch(/settings: initialSettings,/u);
      expect(text).toMatch(/applyStartupEntry\(cells\.surface, entry\);/u);
      const assigner = fs.readFileSync(
        new URL("../../apps/desktop/shell/entry.ts", import.meta.url),
        "utf8",
      );
      expect(assigner).toMatch(/surface\.section\.set\(entry\.section\);/u);
      expect(assigner).toMatch(/surface\.setupOpen\.set\(entry\.setupOpen\);/u);
      expect(assigner).toMatch(
        /if \(entry\.sidebarMode !== null\) surface\.sidebarMode\.set\(entry\.sidebarMode\);/u,
      );
      const result = startupEntry({
        environment: "preview",
        demoMode: false,
        legacySetupTestMode: false,
        settings: initialSettings && (guarded(initialSettings) as never),
      });
      expect(result).toMatchObject({ setupOpen: false, section });
    },
  );

  it("rejects any completion signal beyond dismissed in the entry function", () => {
    for (const dismissed of [false, true]) {
      expect(
        initialSetupPresentation(
          guarded({
            environment: "preview",
            demoMode: false,
            legacySetupTestMode: false,
            dismissed,
            currentStep: "verify",
            openAtLaunch: "browser",
          }) as Parameters<typeof initialSetupPresentation>[0],
        ),
      ).toMatchObject({ section: dismissed ? "browser" : "computer" });
    }
  });
});
