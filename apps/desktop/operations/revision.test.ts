import { describe, expect, it } from "vitest";
import { revisions } from "./revision";

const rows = [{ id: "a" }, { id: "b" }];
const view = (entries = rows, more: object = {}) => ({
  entries,
  writeFailures: 0,
  ...more,
});
type Told = { unchanged?: true; revision: string; entries?: unknown[] };
const teller = () => {
  const told = revisions<ReturnType<typeof view>>();
  return (value: ReturnType<typeof view>, known: unknown) =>
    told(value, known) as unknown as Told;
};

describe("revisions of what the window is told", () => {
  it("tells a window that names none what it always did", () => {
    const told = revisions<ReturnType<typeof view>>();
    const value = view();
    expect(told(value)).toBe(value);
  });

  it("sends no row while nothing changed", () => {
    const told = teller();
    const first = told(view(), "");
    expect(first.entries).toEqual(rows);
    // The same rows in a list of their own, as every read makes one.
    expect(told(view([...rows]), first.revision)).toEqual({
      unchanged: true,
      revision: first.revision,
    });
  });

  it.each([
    ["a row", view([rows[0]!, { id: "b" }])],
    ["one row more", view([...rows, { id: "c" }])],
    ["one row less", view([rows[0]!])],
    ["what surrounds the rows", view(rows, { writeFailures: 1 })],
  ])("tells everything again after %s changed", (_, next) => {
    const told = teller();
    const first = told(view(), "");
    const second = told(next, first.revision);
    expect(second.entries).toEqual(next.entries);
    expect(second.revision).not.toBe(first.revision);
  });

  it("tells everything to a name it does not hold", () => {
    const told = teller();
    const first = told(view(), "");
    const earlier = teller()(view(), "");
    for (const known of ["", earlier.revision, `${first.revision}0`])
      expect(told(view(), known).entries).toEqual(rows);
    // A change the window missed: its own name is behind.
    told(view(rows, { writeFailures: 1 }), "");
    expect(told(view(), first.revision).entries).toEqual(rows);
  });
});
