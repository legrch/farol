import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { Turn } from "./begin";
import { monotonicNow } from "../clock";
import { waitForReceipt } from "./receipt";
import type { ChatGptRouteSurface } from "../surface/surface";

beforeEach(() => vi.useFakeTimers());
afterEach(() => vi.useRealTimers());

const page = { isDestroyed: () => false } as ChatGptRouteSurface;
const turn = (over: object = {}) =>
  ({
    deadline: monotonicNow() + 1_000,
    superseded: () => false,
    route: { surface: () => page },
    ...over,
  }) as unknown as Turn;
const never = () => new Promise<boolean>(() => {});

it("answers what was read and leaves no timer behind", async () => {
  await expect(waitForReceipt(turn(), page, async () => true)).resolves.toBe(
    true,
  );
  expect(vi.getTimerCount()).toBe(0);
});

it("ends at the deadline with no answer", async () => {
  const waiting = waitForReceipt(turn(), page, never);
  await vi.advanceTimersByTimeAsync(1_000);
  await expect(waiting).resolves.toBeNull();
  expect(vi.getTimerCount()).toBe(0);
});

it.each([
  ["the observation was superseded", { superseded: () => true }],
  ["the route shows another page", { route: { surface: () => null } }],
])("is invalidated once %s", async (_, over) => {
  const waiting = waitForReceipt(turn(over), page, never);
  await vi.advanceTimersByTimeAsync(25);
  await expect(waiting).resolves.toBe("invalidated");
  expect(vi.getTimerCount()).toBe(0);
});
