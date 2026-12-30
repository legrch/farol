import { expect, it, vi } from "vitest";
import { maxFrameBytes } from "../../bridge/wire.ts";
import { same, snapshot } from "./snapshot.ts";

it("detaches and freezes nested values and compares only expected fields", () => {
  const input = { args: ["first"] };
  const copy = snapshot(input) as { args: string[] };
  input.args[0] = "later";
  expect(copy).toEqual({ args: ["first"] });
  expect(Object.isFrozen(copy)).toBe(true);
  expect(Object.isFrozen(copy.args)).toBe(true);
  expect(same({ id: 1 }, { id: 1, extra: true })).toBe(true);
  expect(same({ id: 1 }, { id: "1" })).toBe(false);
});

it("rejects accessors without reading them", () => {
  const get = vi.fn(() => "value");
  expect(() =>
    snapshot(Object.defineProperty({}, "key", { enumerable: true, get })),
  ).toThrow();
  expect(get).not.toHaveBeenCalled();
});

it("rejects cycles and accepts repeated independent visits", () => {
  const cycle: unknown[] = [];
  cycle.push(cycle);
  expect(() => snapshot(cycle)).toThrow();
  const shared = { value: true };
  expect(snapshot([shared, shared])).toEqual([shared, shared]);
});

it.each(
  [
    Array(1),
    undefined,
    0.1,
    NaN,
    Infinity,
    Number.MAX_SAFE_INTEGER + 1,
    Number.MIN_SAFE_INTEGER - 1,
    "\ud800",
    { "\udc00": true },
    new Date(0),
    { [Symbol("key")]: 1 },
  ].map((value) => ({ value })),
)("rejects unsupported input %#", ({ value }) => {
  expect(() => snapshot(value)).toThrow();
});

it("admits safe integers and Unicode scalar values", () => {
  const values = [
    Number.MIN_SAFE_INTEGER,
    0,
    Number.MAX_SAFE_INTEGER,
    "🌊",
    null,
    true,
    false,
  ];
  expect(snapshot(values)).toEqual(values);
});

it("allows depth 32 and 8192 nodes including the root", () => {
  let nested: unknown = null;
  for (let i = 0; i < 32; i++) nested = { nested };
  expect(() => snapshot(nested)).not.toThrow();
  expect(() => snapshot({ nested })).toThrow();
  const nodes = { items: Array<null>(8189).fill(null), extra: null };
  expect(() => snapshot(nodes)).not.toThrow();
  expect(() => snapshot({ ...nodes, other: null })).toThrow();
});

it("charges serialized UTF-8 bytes including quotes and escapes", () => {
  const exact = "é".repeat((maxFrameBytes - 2) / 2);
  expect(snapshot(exact)).toBe(exact);
  expect(() => snapshot(exact + "x")).toThrow();
  expect(() => snapshot("\n".repeat(maxFrameBytes / 2))).toThrow();
});
