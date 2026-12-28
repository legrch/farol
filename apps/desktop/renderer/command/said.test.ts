import { describe, expect, it } from "vitest";
import type { Intent } from "../../../../src/ui/renderer/contract";
import type { PageFeedback } from "../feedback";
import { saidText } from "./said";

const said = (result: Partial<Intent> | null, text = "Said.") =>
  ({ request: {}, text, result }) as unknown as PageFeedback;
const unconfirmed =
  "Farol could not confirm the last action; do not repeat it.";

describe("saidText", () => {
  it.each([
    ["nothing said", undefined, false, undefined],
    ["a sentence", said(null), false, "Said."],
    ["no result while down", said(null), true, undefined],
    [
      "a lost outcome while down",
      said({ id: "settings:general.update:", state: "unknown", code: null }),
      true,
      unconfirmed,
    ],
    [
      "a lost Stop while down",
      said({ id: "settings:connector.stop:", state: "unknown", code: null }),
      true,
      unconfirmed,
    ],
    [
      "a lost export while down",
      said({ id: "settings:support.export:", state: "unknown", code: null }),
      true,
      "Said.",
    ],
    [
      "an applied result while down",
      said({ id: "settings:general.update:", state: "applied", code: null }),
      true,
      "Said.",
    ],
  ])("tells %s", (_, feedback, down, expected) => {
    expect(saidText(feedback, down)).toBe(expected);
  });
});
