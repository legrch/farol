/**
 * The candidates the Setup UI offers instead of a file picker. Task's Go owner
 * looks for them, identifies and judges them; none of them is run by that. The
 * execution probe (the engine's `task.codex.probe`) remains the only code path that runs a
 * chosen binary.
 */

export type ExecutableKind = "codex" | "tunnel-client";

export type DiscoverySource =
  | "chatgpt-app"
  | "codex-app"
  | "homebrew"
  | "npm-global"
  | "reviewed-build-dir";

export type DiscoveryOrigin =
  | "reviewed-digest"
  | "signed-by-openai"
  | "signature-other-team"
  | "unsigned"
  | "unknown";

export type DiscoveryVerdict = "offer" | "needs-owner-choice" | "refused";

export type RefusalReason =
  | "not-a-regular-file"
  | "world-or-group-writable"
  | "wrong-owner"
  | "oversize"
  | "changed-during-discovery"
  | "symlink-loop"
  | "unreadable";

export type DiscoveryCandidate = Readonly<{
  /** The fixed or listing-derived path discovery started from. */
  requestedPath: string;
  /** The canonical realpath, or `requestedPath` when it cannot be resolved. */
  path: string;
  source: DiscoverySource;
  bytes?: number;
  sha256?: string;
  origin: DiscoveryOrigin;
  verdict: DiscoveryVerdict;
  refusalReason?: RefusalReason;
}>;

export type DiscoveryResult = Readonly<{
  candidates: readonly DiscoveryCandidate[];
  /** Every fixed path or listed directory discovery touched, found or not. */
  searched: readonly string[];
  /** Present when some place was not judged in time. */
  incomplete?: true;
}>;

export type CodexDiscoveryLink = Readonly<{
  codexDiscovery: Readonly<{ discover: () => Promise<DiscoveryResult> }>;
}>;

// Only Codex is searched for: the tunnel client is the one bundled with the
// app. Without the core nothing is offered.
export async function discoverExecutables(
  kind: ExecutableKind,
  core: CodexDiscoveryLink | null | undefined,
): Promise<DiscoveryResult> {
  if (kind !== "codex" || !core) throw new Error("CODEX_HOST_DISCOVERY_FAILED");
  return core.codexDiscovery.discover();
}
