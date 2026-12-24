import { describe, expect, it } from "vitest";
import { admitBehindSplash, presentLaunch } from "./present";

function launch(platform: NodeJS.Platform) {
  const calls: string[] = [];
  presentLaunch({
    platform,
    setDockIcon: () => calls.push("icon"),
    showStartupSplash: () => calls.push("splash"),
  });
  return calls;
}

describe("launch presentation", () => {
  it("sets the dock icon on macOS only and always offers the splash", () => {
    expect(launch("darwin")).toEqual(["icon", "splash"]);
    expect(launch("linux")).toEqual(["splash"]);
  });
});

describe("admission behind the splash", () => {
  async function admission(platform: NodeJS.Platform, refusal?: Error) {
    const calls: string[] = [];
    const result = await admitBehindSplash({
      platform,
      admit: async () => {
        if (refusal) throw refusal;
        return "admitted";
      },
      closeStartupSplash: () => calls.push("splash-closed"),
    }).catch((error: unknown) => error);
    return { result, calls };
  }

  it("leaves the splash up for an admitted launch", async () => {
    expect(await admission("darwin")).toEqual({
      result: "admitted",
      calls: [],
    });
  });

  it("closes it for a refusal, unless closing it would quit", async () => {
    const refusal = new Error("STARTUP_PROMOTION_BUSY");
    expect(await admission("darwin", refusal)).toEqual({
      result: refusal,
      calls: ["splash-closed"],
    });
    expect(await admission("linux", refusal)).toEqual({
      result: refusal,
      calls: [],
    });
  });
});
