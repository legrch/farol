type Identified = Readonly<{
  handle: string;
  manifest: Readonly<{
    version: string;
    buildId: string;
    archiveSha256: string;
    artifactSha256: string;
  }>;
}>;

/** A staged archive that is not the discovered candidate needs reconciliation. */
export function candidateChanged(
  update: Identified,
  expected: Readonly<{ version: string; buildId: string }>,
): boolean {
  return (
    update.manifest.version !== expected.version ||
    update.manifest.buildId !== expected.buildId
  );
}

type LocalIdentity = Pick<
  Identified["manifest"],
  "buildId" | "archiveSha256" | "artifactSha256"
>;

/** Compare the selection before importing it under a new handle. */
export function localManifestRepeats(
  selected: LocalIdentity,
  original: LocalIdentity,
): boolean {
  return (
    selected.buildId === original.buildId ||
    selected.archiveSha256 === original.archiveSha256 ||
    selected.artifactSha256 === original.artifactSha256
  );
}

/** A local import that repeats the original selected nothing new. */
export function localCandidateRepeats(
  prepared: Identified,
  original: Identified,
): boolean {
  return (
    prepared.handle === original.handle ||
    localManifestRepeats(prepared.manifest, original.manifest)
  );
}
