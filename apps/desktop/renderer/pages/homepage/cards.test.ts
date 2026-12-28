import { describe, expect, it } from "vitest";
import { cardOf, finished } from "../../../../../tests/renderer/home-snapshot";
import { unavailableConnectionStatus } from "../../../ipc/computer/status";

describe("the progress", () => {
  it.each([
    [
      "an update",
      finished({ update: { phase: "applying", version: "0.2.0" } }),
      {},
      "Restarting to update…",
      null,
    ],
    ["a start", finished({ status: "starting" }), {}, "Starting Farol…", null],
    [
      "a check of the log",
      finished({ connectionChecking: true }),
      {},
      "Checking connection…",
      null,
    ],
    [
      "a check of Home",
      finished(),
      { checking: true },
      "Checking connection…",
      "checking",
    ],
  ] as const)("of %s says so", (_, snapshot, page, title, action) => {
    expect(cardOf(snapshot, page)).toMatchObject({
      kind: "progress",
      progress: { title, action },
    });
  });
});

it("says of a transport that fails what the server answers", () => {
  const card = cardOf(
    finished({
      connectionStatus: {
        ...unavailableConnectionStatus,
        state: "unavailable",
        detail: "The current connection is unavailable.",
        validUntilMillis: Date.now() + 60_000,
      },
    }),
  );
  expect(card).toMatchObject({
    kind: "status",
    status: {
      mark: "!",
      title: "Connection needs attention",
      text: { said: "The current connection is unavailable." },
      check: null,
      review: { label: "Review connection", step: "connection" },
    },
  });
});

it("shows the connection's status with its mark, title and text", () => {
  expect(cardOf(finished())).toMatchObject({
    kind: "status",
    status: {
      mark: "✓",
      title: "Connected",
      text: {
        summary: "ChatGPT can reach this Mac",
        workspaces: 1,
        noun: "workspace",
      },
      verification: null,
      review: null,
    },
  });
});
