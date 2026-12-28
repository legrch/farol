import type { WindowSnapshot } from "../../../../src/ui/renderer/contract";

/** What is new of the window's snapshot; the rest stays. */
export type Change = Partial<WindowSnapshot>;

/** What a change brings with it, beside what it says itself. */
export type Consequence = (state: WindowSnapshot, change: Change) => Change;
