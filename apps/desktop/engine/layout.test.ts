import { describe, expect, it } from "vitest";
import { desktopCoreArtifactRoot, desktopDevShellImageMatches } from "./layout";

const root = "/work/farol/_output/dev-core/Contents/Resources/app";
const shell =
  "/work/farol/_output/dev-core/Contents/Frameworks/Farol Dev.app/Contents/MacOS/Electron";

describe("desktop core layout", () => {
  it("runs from the resources it is given, in every environment", () => {
    for (const environment of ["dev", "preview", "owner-preview"] as const)
      expect(desktopCoreArtifactRoot(root, environment)).toBe(root);
  });

  it("refuses a relative or unresolved artifact root", () => {
    for (const bad of ["_output/dev-core", `${root}/../app`, `${root}/`])
      expect(() => desktopCoreArtifactRoot(bad, "dev")).toThrow(
        "DEV_CORE_LAYOUT_INVALID",
      );
  });

  it("matches only the shell of the prepared Dev image", () => {
    expect(desktopDevShellImageMatches(root, shell)).toBe(true);
    expect(desktopDevShellImageMatches(root, `${shell}Helper`)).toBe(false);
    expect(
      desktopDevShellImageMatches(root.replace("dev-core", "other"), shell),
    ).toBe(false);
    expect(desktopDevShellImageMatches("relative", shell)).toBe(false);
  });
});
