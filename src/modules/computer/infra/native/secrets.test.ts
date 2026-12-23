import { describe, expect, it } from "vitest";
import { HOME_CREDENTIAL_STORES, credentialStorePolicy } from "./secrets";
import { DEFAULT_DENIED_PATHS } from "./readonly";

const home = "/Users/example";
const rootDenials = [
  ".env",
  ".ssh",
  ".aws",
  ".gnupg",
  ".git",
  ".git-credentials",
  ".netrc",
  ".pypirc",
  ".docker/config.json",
  ".kube/config",
  "Library/Keychains",
];
// Pure values only. These tests do not claim native helper or Seatbelt proof.
describe("pure repository config policy", () => {
  it("changes only root-relative .npmrc protection", () => {
    expect(DEFAULT_DENIED_PATHS).toEqual(rootDenials);
    expect(HOME_CREDENTIAL_STORES).toEqual([
      ".ssh",
      ".aws",
      ".gnupg",
      ".git-credentials",
      ".netrc",
      ".npmrc",
      ".pypirc",
      ".docker/config.json",
      ".kube/config",
      "Library/Keychains",
    ]);
  });
  it.each([
    "/repo",
    home + "/code/repo",
    home + "/code/.npmrc",
    home + "/code/.NPMRC/ancestor/repo",
    home + "grown/.npmrc",
  ])("keeps ordinary %s roots outside HOME protection", (root) => {
    expect(credentialStorePolicy(root, home)).toEqual({
      kind: "outside",
      deniedPaths: [],
    });
  });
  it.each([
    home + "/.npmrc",
    "/USERS/EXAMPLE/.NPMRC",
    home + "/.NPMRC/child/repo",
  ])("refuses direct and ancestor HOME aliases at %s", (root) => {
    expect(credentialStorePolicy(root, home)).toEqual({ kind: "inside-store" });
  });
  it.each([home, "/Users", "/USERS/EXAMPLE"])(
    "carries HOME protection into enclosing %s roots",
    (root) => {
      const policy = credentialStorePolicy(root, home);
      expect(policy.kind).toBe("outside");
      if (policy.kind !== "outside") throw new Error("unexpected store root");
      expect(policy.deniedPaths).toContain(
        root === "/Users" ? "example/.npmrc" : ".npmrc",
      );
      expect(policy.deniedPaths).not.toContain("code/repo/.npmrc");
    },
  );
});
