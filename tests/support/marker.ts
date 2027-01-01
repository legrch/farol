import { mkdir, writeFile } from "node:fs/promises";
import type { z } from "zod";
import {
  runMarkerPath,
  type RunMarkerSchema,
} from "../../apps/desktop/host/recovery/marker";

// The marker in `stateRoot` as a previous run left it, in the writer's bytes.
export async function leaveRunMarker(
  stateRoot: string,
  left: Readonly<{
    pid: number;
    now: number;
    bootTime: number | null;
    processStart: string | null;
  }>,
): Promise<void> {
  const marker: z.infer<typeof RunMarkerSchema> = {
    schema: 1,
    pid: left.pid,
    startedAt: new Date(left.now).toISOString(),
    bootTime: left.bootTime,
    processStart: left.processStart,
  };
  await mkdir(stateRoot, { recursive: true, mode: 0o700 });
  await writeFile(runMarkerPath(stateRoot), `${JSON.stringify(marker)}\n`, {
    mode: 0o600,
  });
}
