import { describe, expect, it, vi } from "vitest";
import { watchReading } from "./reading";

function fed(...chunks: string[]): number {
  const moved = vi.fn();
  const watch = watchReading(moved);
  for (const chunk of chunks) watch(Buffer.from(chunk));
  return moved.mock.calls.length;
}

describe("the engine's word that its start still reads", () => {
  it("counts each line with a higher count, however the bytes are cut", () => {
    expect(fed("farol-reading 3\n", "farol-reading 9\n")).toBe(2);
    expect(fed("farol-rea", "ding 3", "\nfarol-reading 4\n")).toBe(2);
    expect(fed("farol-reading 3\nfarol-reading 7\n")).toBe(2);
  });

  it("takes no movement from a count that stands or falls", () => {
    expect(fed("farol-reading 5\nfarol-reading 5\nfarol-reading 4\n")).toBe(1);
    expect(fed("farol-reading 0\n")).toBe(0);
  });

  it.each([
    ["another line", "farol backend: PROFILE_BINDING_INVALID\n"],
    ["no line end", "farol-reading 5"],
    ["a word after the count", "farol-reading 5 files\n"],
    ["a word before the line", "note farol-reading 5\n"],
    ["no count", "farol-reading \n"],
    ["a sign", "farol-reading -5\n"],
    ["a count past any store", `farol-reading ${"9".repeat(16)}\n`],
  ])("takes none from %s", (_name, text) => {
    expect(fed(text)).toBe(0);
  });

  it("takes none from the tail of a long line", () => {
    expect(fed("x".repeat(4096), "farol-reading 5\n")).toBe(0);
    expect(fed("x".repeat(4096), "\nfarol-reading 5\n")).toBe(1);
  });
});
