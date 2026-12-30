import { published } from "../../../../../tests/fixtures/steps";
import { describe, expect, it, vi } from "vitest";
import { STOP_UNCONFIRMED } from "../feedback/stop";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import { settings } from "../../../../../tests/renderer/fixture";
import { computerPauseReason } from "./pause";
import type { Receipts } from "./permitted";

const refresh =
  "Farol could not read the current status. Refresh it before continuing.";
const unconfirmed =
  "The last action could not be confirmed. Refresh its saved result before continuing; do not repeat it.";
const id = "settings:computer.rename:";
const stop = "settings:connector.stop:";
const intent = (
  state: Intent["state"],
  code: string | null = null,
  key = id,
): Record<string, Intent> => ({ [key]: { id: key, state, code } });

type Change = {
  intents?: Record<string, Intent>;
  fileMark?: boolean;
  folderCheck?: string;
  earlierClient?: string;
  kept?: Record<string, Intent>;
  unretained?: boolean;
  [field: string]: unknown;
};

function window_({
  intents = {} as Record<string, Intent>,
  fileMark = false,
  folderCheck = undefined as string | undefined,
  earlierClient = undefined as string | undefined,
  kept = {} as Record<string, Intent>,
  unretained = false,
  ...change
}: Change = {}) {
  const value = settings();
  value.setup.computer.outcomeUnknown = fileMark;
  const snapshot = {
    status: "current",
    runtime: "ready",
    buildId: "b1",
    intents,
    activity: [],

    configuration: {
      ...published(value),
      folderCheck,
      earlierClient,
    },
    ...change,
  } as unknown as WindowSnapshot;
  const feedback = {
    intents: kept,
    pages: {},
    unretained,
    changed: vi.fn(),
  } as unknown as Receipts;
  return computerPauseReason(snapshot, feedback);
}

describe("computerPauseReason", () => {
  it.each([
    ["nothing is in the way", {}, null],
    [
      "the file mark is being checked",
      { fileMark: true, folderCheck: "checking" },
      "Farol is checking folder access.",
    ],
    [
      "the check of the file mark waits",
      { fileMark: true, folderCheck: "waiting" },
      "Farol is checking folder access.",
    ],
    [
      "the Stop before that check is unconfirmed",
      { fileMark: true, folderCheck: "stop-unconfirmed" },
      "The connection stop is not confirmed, so folder access is not checked.",
    ],
    [
      "the check of the file mark failed",
      { fileMark: true, folderCheck: "failed" },
      null,
    ],
    [
      "an earlier client is still open",
      {
        intents: intent("unknown", "CONNECTOR_EARLIER_CLIENT_ENDING", stop),
        earlierClient: "closing",
      },
      "The previous connection is still closing. Farol checks again by itself.",
    ],
    [
      "a Stop of the snapshot is unconfirmed",
      { intents: intent("unknown", null, stop) },
      STOP_UNCONFIRMED,
    ],
    [
      "a Stop the window keeps is unconfirmed",
      { kept: intent("unknown", null, stop), unretained: true },
      STOP_UNCONFIRMED,
    ],
    [
      "a withdrawal is to be made again",
      {
        intents: intent("unknown", "SETTINGS_UNCONFIRMED_HELD_UNTIL_RESTART"),
      },
      "Refresh status before you give more access.",
    ],
    ["an outcome is unknown", { intents: intent("unknown") }, unconfirmed],
    ["a receipt was lost", { unretained: true }, unconfirmed],
    [
      "a lost receipt beside the file mark",
      { fileMark: true, unretained: true },
      unconfirmed,
    ],
    [
      "a command is under way",
      { intents: intent("pending") },
      "Wait for the current check to finish.",
    ],
    ["the window is stale", { status: "stale" }, refresh],
    ["the runtime is not ready", { runtime: "starting" }, refresh],
    ["no build was heard", { buildId: null }, refresh],
    [
      "the settings were not read",
      { configuration: { status: "error" } },
      refresh,
    ],
  ])("says why when %s", (_, change, expected) => {
    expect(window_(change)).toBe(expected);
  });
});
