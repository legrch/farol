import { describe, expect, it } from "vitest";
import { workspaceId } from "../../../../../tests/renderer/setup-fixture";
import {
  cardOf,
  disconnected,
  finished,
} from "../../../../../tests/renderer/home-snapshot";

describe("the problem of a finished setup", () => {
  const lost = (id: string) => ({
    [id]: { id, state: "unknown" as const, code: null },
  });
  const refusedFolder = `settings:computer.verify-workspace:${workspaceId}`;
  it.each([
    [
      "state",
      finished({ status: "stale" }),
      "Setup complete · connection needs attention",
      "Refresh state",
      "refresh",
    ],
    [
      "folders",
      finished({
        status: "stale",
        intents: {
          [refusedFolder]: {
            id: refusedFolder,
            state: "refused",
            code: "WORKSPACE_PATH_REFUSED",
          },
        },
      }),
      "Setup complete · workspace needs attention",
      "Review workspaces",
      "folders",
    ],
    [
      "connection",
      disconnected(),
      "Setup complete · connection needs attention",
      "Review connection",
      "connection",
    ],
  ] as const)("is %s", (name, snapshot, title, button, action) => {
    expect(cardOf(snapshot)).toMatchObject({
      kind: "problem",
      problem: { name, title, button, action },
    });
  });

  it("is signin after a lost sign-in action", () => {
    const card = cardOf(
      finished({ intents: lost("settings:chatgpt.verify:") }),
    );
    expect(card).toMatchObject({
      kind: "problem",
      problem: {
        name: "signin",
        title: "Connected · sign-in needs attention",
        button: "Review sign-in",
      },
    });
  });

  it("is absent while a check of Home's own is under way", () => {
    expect(cardOf(finished({ status: "stale" }), { checking: true }).kind).toBe(
      "progress",
    );
  });
});
