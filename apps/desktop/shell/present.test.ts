import { describe, expect, it } from "vitest";
import { presentLaunch } from "./present";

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
