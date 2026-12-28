import { describe, expect, it } from "vitest";
import { currentConnectorAttachment } from "./wait";
import {
  fixtureBuildId,
  fixtureWorkspaceId,
  guidedSettingsFixture,
} from "../../../tests/fixtures/guided-onboarding";

describe("the attachment that stands", () => {
  it("accepts explicit empty-catalogue proof without manufacturing file access", () => {
    const settings = guidedSettingsFixture();
    const workspace = settings.computer.workspaces[0]!;
    settings.computer.workspaces = [];
    settings.setup.computer.verified = null;
    // Removing a folder never turns its previous proof into catalogue proof.
    expect(currentConnectorAttachment(settings, fixtureBuildId)).toBeNull();
    settings.connectors.secureMcp.attachment!.workspaceId = null;
    settings.setup.connect.verified!.workspaceId = null;
    expect(currentConnectorAttachment(settings, fixtureBuildId, null)).toEqual(
      settings.connectors.secureMcp.attachment,
    );
    expect(
      currentConnectorAttachment(settings, fixtureBuildId, fixtureWorkspaceId),
    ).toBeNull();
    expect(settings.setup.computer.verified).toBeNull();
    settings.computer.workspaces = [workspace];
    expect(
      currentConnectorAttachment(settings, fixtureBuildId, null),
    ).toBeNull();
  });

  it("reads a completed attachment after its challenge was consumed", () => {
    const settings = guidedSettingsFixture();
    expect(settings.connectors.secureMcp.challenge).toBeNull();
    expect(
      currentConnectorAttachment(settings, fixtureBuildId, fixtureWorkspaceId),
    ).toEqual(settings.connectors.secureMcp.attachment);
    expect(
      currentConnectorAttachment(
        settings,
        fixtureBuildId,
        "00000000-0000-4000-8000-000000000099",
      ),
    ).toBeNull();
  });

  it("does not treat stale or uncertain saved proof as current", () => {
    const settings = guidedSettingsFixture();
    settings.setup.connect.outcomeUnknown = true;
    expect(currentConnectorAttachment(settings, fixtureBuildId)).toBeNull();
    settings.setup.connect.outcomeUnknown = false;
    expect(currentConnectorAttachment(settings, "f".repeat(64))).toBeNull();
    settings.connectors.secureMcp.runtime!.runtimeGeneration = "f".repeat(64);
    expect(currentConnectorAttachment(settings, fixtureBuildId)).toBeNull();
  });
});
