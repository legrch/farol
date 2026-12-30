import { published } from "../../../../../tests/fixtures/steps";
import { describe, expect, it } from "vitest";
import { guidedSettingsFixture } from "../../../../../tests/fixtures/guided-onboarding";
import type { WindowSnapshot } from "../../contract/snapshot";
import { initial } from "../../window/snapshot";
import {
  EARLIER_CLIENT_ENDING as code,
  earlierClientClosed,
  earlierClientSaid,
  earlierClientSentence,
} from "./earlier";

type Phase = "closing" | "open" | "closed";
function snapshot(phase?: Phase, uncertain = false): WindowSnapshot {
  const settings = guidedSettingsFixture();
  settings.setup.connect.outcomeUnknown = uncertain;
  return {
    ...initial,
    configuration: {
      ...published(settings),
      ...(phase ? { earlierClient: phase } : {}),
    },
  };
}

describe("the sentence over an earlier client", () => {
  const said = (phase: Phase | undefined, ofStop: boolean, given = code) =>
    earlierClientSentence(given, ofStop, snapshot(phase));

  it("asks nothing of the owner while Go is asking", () => {
    expect(said("closing", true)).toBe(
      "The previous connection is still closing. Farol checks again by itself.",
    );
    expect(said("closing", false)).toBe(
      "The previous connection is still closing. You may start again when it has closed.",
    );
  });

  it("says what is known after the last question and once it closed", () => {
    for (const ofStop of [true, false])
      expect(said("open", ofStop)).toBe(
        "The previous connection has not closed, and Farol has stopped checking. Restarting your Mac ends it.",
      );
    expect(said("closed", true)).toBe("The previous connection has closed.");
    expect(said("closed", false)).toBe(
      "The previous connection has closed. You may start again.",
    );
  });

  it("is silent for another code and where Go says nothing", () => {
    expect(said(undefined, true)).toBeNull();
    expect(said("closing", true, "CONNECTOR_STOP_UNCONFIRMED")).toBeNull();
  });
});

it("speaks for the first result that waited for that client", () => {
  const of = (id: string, given: string | null) =>
    ({ id, state: "unknown", code: given }) as const;
  expect(
    earlierClientSaid(
      [
        of("settings:computer.rename:", null),
        of("settings:connector.start:", code),
        of("settings:connector.stop:", code),
      ],
      snapshot("closed"),
    ),
  ).toBe("The previous connection has closed. You may start again.");
  expect(earlierClientSaid([], snapshot("closed"))).toBeNull();
});

it("is over once Go says it closed and owes no Stop", () => {
  expect(earlierClientClosed({ code }, snapshot("closed"))).toBe(true);
  expect(earlierClientClosed({ code }, snapshot("closed", true))).toBe(false);
  expect(earlierClientClosed({ code }, snapshot("open"))).toBe(false);
  expect(earlierClientClosed({ code: null }, snapshot("closed"))).toBe(false);
});
