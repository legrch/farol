import type { QuitTrace, QuitTracePhase } from "../quit/trace";
import { createCell } from "./cell";

// Mutable host state, one factory per group of values that change together,
// never one bag for all of them. Main creates a group, hands `set` only to the
// group's writers and lends every reader a getter, so a later write is seen at
// the moment of the read. Nothing here observes, validates or copies a value.

/** Quit's diagnostic trace, the phase it reports, and the drain's verdict. */
export function quitCells() {
  return {
    /** Diagnostic only: the last stage a Quit reached, never authority. */
    trace: createCell<QuitTrace | null>(null),
    tracePhase: createCell<QuitTracePhase>("startup"),
    /**
     * Set once the drain receipt says nothing is left; lets the launcher end an
     * exit teardown that hangs (Electron 44, 2026-11-23).
     */
    drained: createCell(false),
  };
}
