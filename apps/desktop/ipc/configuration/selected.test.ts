import { describe, expect, it } from "vitest";
import { ProductSettingsSchema, SecureMcpAppSelectionSchema } from "./contract";
import { connectorConfirmed, selectedConnectorApp } from "./selected";
import { guidedSettingsFixture } from "../../../../tests/fixtures/guided-onboarding";

describe("explicit NEW connector app selection", () => {
  it("has no legacy or environment-derived target in existing settings", () => {
    const connector = ProductSettingsSchema.parse(guidedSettingsFixture())
      .connectors.secureMcp;
    expect(selectedConnectorApp(connector)).toBeNull();
  });
  it("binds one owner-selected label to the exact current tunnel and generation", () => {
    const connector = guidedSettingsFixture().connectors.secureMcp;
    const selected = {
      ...connector,
      chatgptApp: {
        name: "NEW fixture",
        tunnelId: connector.tunnelId!,
        connectorGeneration: connector.generation,
      },
    };
    expect(selectedConnectorApp(selected)).toBe("NEW fixture");
    expect(
      selectedConnectorApp({
        ...selected,
        generation: selected.generation + 1,
      }),
    ).toBeNull();
    expect(
      selectedConnectorApp({ ...selected, tunnelId: "different" }),
    ).toBeNull();
  });
  it.each(["", "@Farol", "Farol\nOther", "a".repeat(65)])(
    "refuses invalid label %s",
    (name) => {
      expect(
        SecureMcpAppSelectionSchema.safeParse({
          name,
          tunnelId: "fixture",
          connectorGeneration: 1,
        }).success,
      ).toBe(false);
    },
  );
});

describe("connected app confirmation", () => {
  const settings = () => ProductSettingsSchema.parse(guidedSettingsFixture());
  const confirmed = () => {
    const current = settings();
    const connector = current.connectors.secureMcp;
    connector.confirmed = {
      tunnelId: connector.tunnelId!,
      connectorGeneration: connector.generation,
      confirmedAt: "2026-07-22T00:00:00.000Z",
    };
    return current;
  };
  it("is absent until a call was recorded", () => {
    const never = settings();
    never.connectors.secureMcp.confirmed = null;
    expect(connectorConfirmed(never)).toBe(false);
  });
  it("holds whatever the runtime and folders became", () => {
    const current = confirmed();
    current.connectors.secureMcp.runtime = null;
    current.computer.generation += 1;
    expect(connectorConfirmed(current)).toBe(true);
  });
  it("ends with a changed tunnel or key", () => {
    const tunnel = confirmed();
    tunnel.connectors.secureMcp.tunnelId = "tunnel_other";
    expect(connectorConfirmed(tunnel)).toBe(false);
    const key = confirmed();
    key.connectors.secureMcp.generation += 1;
    expect(connectorConfirmed(key)).toBe(false);
  });
});
