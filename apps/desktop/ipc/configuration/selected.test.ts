import { expect, it } from "vitest";
import { guidedSettingsFixture } from "../../../../tests/fixtures/guided-onboarding";
import { connectorAssessment } from "./selected";

it("leaves a saved selection unassessed until the engine publishes it", () => {
  const settings = guidedSettingsFixture();
  const connector = settings.connectors.secureMcp;
  connector.chatgptApp = {
    name: "Saved",
    tunnelId: connector.tunnelId!,
    connectorGeneration: connector.generation,
  };
  expect(connectorAssessment({ status: "ready", settings })).toBeUndefined();
});
