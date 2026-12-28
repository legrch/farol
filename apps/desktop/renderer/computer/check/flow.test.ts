import { describe, expect, it } from "vitest";
import type { Destination } from "../../contract/destination";
import type { RendererFacade } from "../../contract/facade";
import {
  confirmationReadMade,
  markSeparateTest,
  noteConfirmationRead,
  separateTestAsked,
  withdrawSeparateTest,
} from "./flow";

const window = () => ({}) as RendererFacade;
const setup = { area: "setup" } as unknown as Destination;

describe("what outlives the check's page", () => {
  it("keeps an asked separate test per window until it is withdrawn", () => {
    const facade = window();
    expect(separateTestAsked(facade, "a")).toBe(false);
    withdrawSeparateTest(facade, "a");
    markSeparateTest(facade, "a");
    markSeparateTest(facade, "b");
    expect(separateTestAsked(facade, "a")).toBe(true);
    expect(separateTestAsked(window(), "a")).toBe(false);
    withdrawSeparateTest(facade, "a");
    expect(separateTestAsked(facade, "a")).toBe(false);
    expect(separateTestAsked(facade, "b")).toBe(true);
  });

  it("remembers the last automatic read by its binding and visit", () => {
    const facade = window();
    expect(confirmationReadMade(facade, "a", setup)).toBe(false);
    noteConfirmationRead(facade, "a", setup);
    expect(confirmationReadMade(facade, "a", setup)).toBe(true);
    expect(confirmationReadMade(facade, "b", setup)).toBe(false);
    // Another visit of the same page is a new destination.
    expect(confirmationReadMade(facade, "a", { ...setup })).toBe(false);
    expect(confirmationReadMade(window(), "a", setup)).toBe(false);
  });
});
