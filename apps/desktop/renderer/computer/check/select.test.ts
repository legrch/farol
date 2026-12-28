import { describe, expect, it, vi } from "vitest";
import { selectApp } from "./select";

const chosen = {
  appName: "Farol",
  nameValid: true,
  tunnelId: "synthetic-tunnel" as string | null,
  connectorGeneration: 1,
};
const port = (busy = false) => ({
  busy: { current: busy },
  run: vi.fn(async () => null),
});

describe("saving the app's name", () => {
  it("sends the name once, for this tunnel", async () => {
    const p = port();
    await selectApp(p, chosen);
    expect(p.run.mock.calls).toEqual([
      [
        {
          kind: "connector.select-chatgpt-app",
          name: "Farol",
          tunnelId: "synthetic-tunnel",
          connectorGeneration: 1,
        },
      ],
    ]);
  });

  it.each([
    ["an invalid name", { nameValid: false }, false],
    ["no tunnel", { tunnelId: null }, false],
    ["a test under way", {}, true],
  ])("sends nothing with %s", async (_case, change, busy) => {
    const p = port(busy);
    await selectApp(p, { ...chosen, ...change });
    expect(p.run).not.toHaveBeenCalled();
  });
});
