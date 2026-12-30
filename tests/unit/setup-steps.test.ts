import { expect, it } from "vitest";
import {
  fixtureBuildId,
  guidedSettingsFixture,
} from "../fixtures/guided-onboarding";
import { published } from "../fixtures/steps";

function selected() {
  const settings = guidedSettingsFixture();
  const connector = settings.connectors.secureMcp;
  connector.chatgptApp = {
    name: "Farol",
    tunnelId: connector.tunnelId!,
    connectorGeneration: connector.generation,
  };
  return settings;
}

it("publishes the four marks for the current build and saved grants", () => {
  const settings = selected();
  expect(published(settings, fixtureBuildId).steps).toEqual({
    signin: true,
    folders: true,
    connection: true,
    attachment: true,
  });
  expect(published(settings, "f".repeat(64)).steps).toEqual({
    signin: false,
    folders: false,
    connection: false,
    attachment: false,
  });
});

it("keeps confirmation across a folder recheck and withdraws it for a new key", () => {
  const settings = selected();
  const connector = settings.connectors.secureMcp;
  settings.computer.workspaces[0]!.accessCheck = null;
  expect(published(settings, fixtureBuildId).steps).toEqual({
    signin: true,
    folders: false,
    connection: true,
    attachment: true,
  });
  connector.generation++;
  connector.runtime!.connectorGeneration = connector.generation;
  connector.chatgptApp!.connectorGeneration = connector.generation;
  expect(published(settings, fixtureBuildId).steps).toMatchObject({
    connection: true,
    attachment: false,
  });
});

it("withholds every mark while the connection outcome is unknown", () => {
  const settings = selected();
  settings.setup.connect.outcomeUnknown = true;
  expect(published(settings, fixtureBuildId).steps).toEqual({
    signin: false,
    folders: false,
    connection: false,
    attachment: false,
  });
});
