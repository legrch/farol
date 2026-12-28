import { describe, expect, it } from "vitest";
import { guidedSetupSelected, initialSetupPresentation } from "./entry";

describe("initial setup presentation", () => {
  it("opens unfinished DEV onboarding in the Connections sidebar", () => {
    expect(
      initialSetupPresentation({
        environment: "dev",
        dismissed: false,
        currentStep: "connect",
        openAtLaunch: "browser",
      }),
    ).toEqual({
      setupOpen: false,
      setupStep: 2,
      section: "computer",
    });
  });

  it("opens packaged Preview setup inside the app and preserves completed DEV preference", () => {
    expect(
      initialSetupPresentation({
        environment: "preview",
        dismissed: false,
        currentStep: "computer",
        openAtLaunch: "activity",
      }),
    ).toEqual({
      setupOpen: false,
      setupStep: 1,
      section: "computer",
    });
    expect(
      initialSetupPresentation({
        environment: "dev",
        dismissed: true,
        currentStep: "verify",
        openAtLaunch: "settings",
      }),
    ).toEqual({
      setupOpen: false,
      setupStep: 4,
      section: "settings",
    });
  });
});

describe("guided Setup selection", () => {
  it("keeps Home on the non-browser native surface without rewriting explicit launch choices", () => {
    for (const [openAtLaunch, section] of [
      ["home", "settings"],
      ["browser", "browser"],
      ["computer", "computer"],
      ["activity", "activity"],
      ["settings", "settings"],
    ] as const) {
      const input = {
        environment: "dev",
        dismissed: true,
        currentStep: "verify",
        openAtLaunch,
      } as const;
      expect(initialSetupPresentation(input)).toMatchObject({
        setupOpen: false,
        section,
      });
      expect(input.openAtLaunch).toBe(openAtLaunch);
    }
  });
  it.each(["preview", "dev"] as const)(
    "selects sidebar Setup in normal %s",
    (environment) => {
      expect(guidedSetupSelected({ environment, demoMode: false })).toBe(true);
      expect(
        initialSetupPresentation({
          environment,
          demoMode: false,
          dismissed: false,
          currentStep: "computer",
          openAtLaunch: "browser",
        }),
      ).toEqual({ setupOpen: false, setupStep: 1, section: "computer" });
    },
  );
  it.each(["preview", "dev"] as const)(
    "keeps explicit demo and legacy fixture modes separate in %s",
    (environment) => {
      expect(guidedSetupSelected({ environment, demoMode: true })).toBe(false);
      expect(
        guidedSetupSelected({
          environment,
          demoMode: false,
          legacySetupTestMode: true,
        }),
      ).toBe(false);
      expect(
        initialSetupPresentation({
          environment,
          demoMode: false,
          legacySetupTestMode: true,
          dismissed: false,
          currentStep: "chatgpt",
          openAtLaunch: "browser",
        }),
      ).toEqual({ setupOpen: true, setupStep: 0, section: "browser" });
    },
  );
});
