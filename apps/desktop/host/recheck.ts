import type { SettingsDocuments } from "../bridge/settings";
import type { probeCodexHost } from "../provider/probe";
import type { DesktopAdmission } from "./admission";

type RecheckPorts = Readonly<{
  documents: () =>
    Pick<SettingsDocuments, "unproven" | "prove"> | null | undefined;
  admission: Pick<DesktopAdmission, "closed" | "occupied" | "reserveAdmitted">;
  probe: typeof probeCodexHost;
  scratchRoot: () => string;
  buildId: string;
}>;

/**
 * The proofs of the chosen Codex are held by the engine in memory only. Where it
 * says that it wants them and has none, the desktop checks that file again by
 * itself, once per engine start. The check only reads, and its result is saved
 * nowhere. A file that is no longer the chosen one, or a check that fails, gives
 * no proof and is not tried again; the owner is told nothing.
 *
 * It is a task of the Codex host like the owner's own check, and none begins
 * beside one or once Farol is closing. Once given up it starts nothing, a running
 * command is ended and nothing is handed to the engine. It holds no update back:
 * it only reads, and under one it hands nothing over.
 */
export async function recheckCodexHost(
  ports: RecheckPorts,
  signal: AbortSignal,
): Promise<void> {
  const documents = ports.documents();
  const chosen = documents?.unproven;
  const { admission } = ports;
  const over = () => signal.aborted || admission.closed();
  if (!documents || !chosen || over()) return;
  if (admission.occupied("codex-host-task")) return;
  const reservation = admission.reserveAdmitted("codex-host-task", null, true);
  try {
    if ((await reservation.refusal()) || over()) return;
    const probe = await ports.probe({
      executablePath: chosen.executablePath,
      scratchRoot: ports.scratchRoot(),
      expectedDiscovery: {
        canonicalPath: chosen.executablePath,
        sha256: chosen.executableSha256,
      },
      signal,
    });
    if (over()) return;
    await documents.prove(
      JSON.stringify({
        executablePath: probe.executablePath,
        executableSha256: probe.executableSha256,
        version: probe.version,
        protocol: probe.protocol,
        schemaSha256: probe.schemaSha256,
        taskSource: probe.taskSource,
        taskControls: probe.taskControls,
        buildId: ports.buildId,
      }),
    );
  } catch {
    // Without a proof the actions that need one are refused by name, as before.
  } finally {
    reservation.release();
  }
}

type HostCheck = Readonly<{ close: () => Promise<void> }>;

/** Whether a host check that somebody waits for runs: not the desktop's own. */
export function askedCheckRunning(running: Iterable<HostCheck>): boolean {
  return [...running].some((check) => !("yields" in check));
}

/**
 * Starts the check beside whatever is going on. It stands among the running host
 * checks until it ends, so that Quit gives it up and waits for it.
 */
export function startCodexRecheck(
  ports: RecheckPorts,
  running: Set<HostCheck>,
): void {
  const given = new AbortController();
  const done = recheckCodexHost(ports, given.signal);
  const check = {
    yields: true,
    close: () => {
      given.abort();
      return done;
    },
  };
  running.add(check);
  void done.finally(() => running.delete(check));
}

/** Gives up the desktop's own check, whose engine is gone; no other one. */
export function endCodexRecheck(running: Iterable<HostCheck>): void {
  for (const check of running) if ("yields" in check) void check.close();
}
