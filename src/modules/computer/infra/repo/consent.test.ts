import { describe, expect, it } from "vitest";
import { guidedSettingsFixture } from "../../../../../tests/fixtures/guided-onboarding";
import { ownerComputerConsentDigest } from "./consent";

describe("complete C7 owner-consent fingerprint", () => {
  it("excludes transient revision/runtime/device observations but retains owner choices", async () => {
    const original = { settings: guidedSettingsFixture() };
    const selected = structuredClone(original.settings);
    const originalDigest = ownerComputerConsentDigest(selected);
    selected.revision += 1;
    selected.computer.generation += 1;
    selected.connectors.secureMcp.runtime = null;
    expect(ownerComputerConsentDigest(selected)).toBe(originalDigest);
    selected.computer.commands =
      selected.computer.commands === "workspace" ? "none" : "workspace";
    expect(ownerComputerConsentDigest(selected)).not.toBe(originalDigest);
    selected.computer.commands = original.settings.computer.commands;
    selected.computer.filePolicy =
      selected.computer.filePolicy === "approved-roots-v1"
        ? ""
        : "approved-roots-v1";
    expect(ownerComputerConsentDigest(selected)).not.toBe(originalDigest);

    const withRoot = structuredClone(original.settings);
    withRoot.computer.workspaces.push({
      workspaceId: "scope-one",
      root: "/Users/example/project",
      label: "Project",
      access: "read",
      excludedPaths: [],
    });
    const scopeDigest = ownerComputerConsentDigest(withRoot);
    const relabelled = structuredClone(withRoot);
    relabelled.computer.workspaces[0]!.label = "Presentation only";
    expect(ownerComputerConsentDigest(relabelled)).toBe(scopeDigest);
    const restricted = structuredClone(withRoot);
    restricted.computer.workspaces[0]!.excludedPaths = [
      "/Users/example/project/private",
    ];
    expect(ownerComputerConsentDigest(restricted)).not.toBe(scopeDigest);
    const accessChanged = structuredClone(withRoot);
    accessChanged.computer.workspaces[0]!.access = "write";
    expect(ownerComputerConsentDigest(accessChanged)).not.toBe(scopeDigest);
    const gitChoice = structuredClone(withRoot);
    gitChoice.computer.workspaces[0]!.gitHistoryApproved = true;
    expect(ownerComputerConsentDigest(gitChoice)).not.toBe(scopeDigest);
  });
});
