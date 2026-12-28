import { z } from "zod";

// The marker that the desktop writes before the engine is asked for a package at
// Quit, and the report of what is still open. Nothing here reads or writes a
// file. The engine writes every other record of an update.

/** The report the trusted obligations observer prints about this process. */
export const DrainReport = z.strictObject({
  drained: z.boolean(),
  obligationCount: z.number(),
  unreadableCount: z.number(),
  changedCount: z.number(),
});

/** The marker that fences a staged package, and its copy when one exists. */
export function cleanupMarkerFor(handle: string, operationRoot?: string) {
  return {
    schema: "farol.update-package-cleanup/1",
    handle,
    ...(operationRoot === undefined ? {} : { operationRoot }),
  };
}
