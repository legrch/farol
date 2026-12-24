import type { SettingsDocuments } from "../bridge/settings";
import type { probeCodexHost } from "../provider/probe";

/**
 * The proofs of the chosen Codex are held by the engine in memory only. Where it
 * says that it wants them and has none, the desktop checks that file again by
 * itself, once per engine start. The check only reads, and its result is saved
 * nowhere. A file that is no longer the chosen one, or a check that fails, gives
 * no proof and is not tried again; the owner is told nothing.
 */
export async function recheckCodexHost(
  ports: Readonly<{
    documents: () =>
      Pick<SettingsDocuments, "unproven" | "prove"> | null | undefined;
    probe: typeof probeCodexHost;
    scratchRoot: () => string;
    buildId: string;
  }>,
): Promise<void> {
  const documents = ports.documents();
  const chosen = documents?.unproven;
  if (!documents || !chosen) return;
  try {
    const probe = await ports.probe({
      executablePath: chosen.executablePath,
      scratchRoot: ports.scratchRoot(),
      expectedDiscovery: {
        canonicalPath: chosen.executablePath,
        sha256: chosen.executableSha256,
      },
    });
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
  }
}
