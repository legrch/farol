export type RevisionedConfigurationSnapshot =
  | Readonly<{
      status: "ready";
      settings: Readonly<{ revision: number }>;
      sequence?: string | undefined;
      engineGeneration?: number | undefined;
      assessment?: Readonly<{ buildId: string }> | undefined;
    }>
  | Readonly<{ status: "error" }>;

// Every attached engine starts its own sequence. Generations follow the order
// in which main attached those engines, even across a restart of the same build.
export function publicationOrder(
  current: RevisionedConfigurationSnapshot,
  incoming: RevisionedConfigurationSnapshot,
): number {
  if (current.status !== "ready" || incoming.status !== "ready") return 1;
  if (!current.sequence) return 1;
  if (
    !incoming.sequence ||
    incoming.assessment?.buildId !== current.assessment?.buildId
  )
    return -1;
  if (incoming.engineGeneration !== current.engineGeneration)
    return (incoming.engineGeneration ?? 0) - (current.engineGeneration ?? 0);
  const next = BigInt(incoming.sequence);
  const shown = BigInt(current.sequence);
  if (next === shown)
    return incoming.settings.revision === current.settings.revision ? 0 : -1;
  return next > shown ? 1 : -1;
}

/** Catalogue evidence belongs to the configuration snapshot in its reply. */
export function configurationEvidenceRevision(
  current: RevisionedConfigurationSnapshot,
  response: RevisionedConfigurationSnapshot,
  isLatestRequest: boolean,
): number | null {
  if (
    !isLatestRequest ||
    current.status !== "ready" ||
    response.status !== "ready" ||
    publicationOrder(current, response) < 0 ||
    response.settings.revision !== current.settings.revision
  )
    return null;
  return response.settings.revision;
}
