import { describe, expect, it } from "vitest";
import { revisions } from "./revision";

const rows = [{ id: "a" }, { id: "b" }];
const view = (entries = rows, more: object = {}) => ({
  entries,
  writeFailures: 0,
  ...more,
});
type Told = {
  unchanged?: true;
  revision: string;
  since?: string;
  delta?: unknown[];
  entries?: unknown[];
};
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

  const many = ["a", "b", "c", "d", "e"].map((id) => ({ id }));
  const [a, b, c, d, e] = many as [
    { id: string },
    { id: string },
    { id: string },
    { id: string },
    { id: string },
  ];
  const f = { id: "f" };

  it.each([
    ["a row is new", [...many, f], [[0, 5], f]],
    ["the oldest row left for a new one", [b, c, d, e, f], [[1, 4], f]],
    ["a row is written again", [a, b, f, d, e], [[0, 2], f, [3, 2]]],
    [
      "a row is gone",
      [a, b, d, e],
      [
        [0, 2],
        [3, 2],
      ],
    ],
    ["a row came late", [a, b, f, c, d, e], [[0, 2], f, [2, 3]]],
  ])("sends what the window lacks when %s", (_, next, delta) => {
    const told = teller();
    const first = told(view(many), "");
    expect(told(view(next), first.revision)).toEqual({
      writeFailures: 0,
      revision: expect.not.stringMatching(first.revision),
      since: first.revision,
      delta,
    });
  });

  it("sends no row when only what surrounds them changed", () => {
    const told = teller();
    const first = told(view(many), "");
    const second = told(view(many, { writeFailures: 1 }), first.revision);
    expect(second).toMatchObject({ writeFailures: 1, delta: [[0, 5]] });
    expect(second).not.toHaveProperty("entries");
  });

  it.each([
    ["every row is new", many.map((row) => ({ ...row }))],
    ["the order is turned about", [...many].reverse()],
    ["no row is left", []],
  ])("tells everything when %s", (_, next) => {
    const told = teller();
    const first = told(view(many), "");
    const second = told(view(next), first.revision);
    expect(second.entries).toEqual(next);
    expect(second).not.toHaveProperty("delta");
  });

  it("tells everything to a name it does not hold", () => {
    const told = teller();
    const first = told(view(), "");
    const earlier = teller()(view(), "");
    for (const known of ["", earlier.revision, `${first.revision}0`])
      expect(told(view(), known).entries).toEqual(rows);
    // A change the window missed: its own name is behind, and the rows it
    // holds are no longer at hand here.
    told(view([...rows, { id: "c" }]), "");
    expect(told(view(), first.revision).entries).toEqual(rows);
  });
});
