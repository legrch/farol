import { expect, it } from "vitest";
import type { WindowSnapshot } from "../../../../../src/ui/renderer/contract";
import { initial } from "../../snapshot";
import { browserMayShow, showsBrowser } from "./browser";

const known: WindowSnapshot = {
  ...initial,
  status: "stale",
  buildId: "a".repeat(64),
};
const present = (state: "pending" | "unknown" | "applied") =>
  ({ id: "settings:chatgpt.present-browser:", state, code: null }) as const;

it("shows the page of a known window without its settings", () => {
  expect(browserMayShow(known, [])).toBe(true);
  expect(browserMayShow(initial, [])).toBe(false);
  expect(browserMayShow({ ...known, status: "incompatible" }, [])).toBe(false);
});

it("does not show it twice", () => {
  expect(browserMayShow(known, [present("pending")])).toBe(false);
  expect(browserMayShow(known, [present("applied")])).toBe(true);
  expect(
    browserMayShow(
      { ...known, intents: { [present("unknown").id]: present("unknown") } },
      [],
    ),
  ).toBe(false);
});

it("knows the commands that only show it", () => {
  expect(showsBrowser("chatgpt.open-browser")).toBe(true);
  expect(showsBrowser("chatgpt.open-sign-in")).toBe(false);
});
