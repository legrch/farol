// The live check of Codex an earlier version stored under
// `nativeHosts.codex.liveVerification`. Nothing writes it any more; a settings
// file that holds one still opens.
export function storedLiveVerification(
  bound: Readonly<{
    executableSha256: string;
    schemaSha256: string;
    buildId: string;
  }>,
) {
  return {
    model: "gpt-6-astra" as const,
    dynamicTool: "farol_ping" as const,
    verifiedAt: "2026-09-16T10:00:00.000Z",
    ...bound,
  };
}

// The native Agent proof an earlier version stored under
// `nativeHosts.codex.agentVerification`. Nothing writes it any more; a settings
// file that holds one still opens.
export function storedAgentVerification(
  bound: Readonly<{
    executableSha256: string;
    schemaSha256: string;
    buildId: string;
    workspaceId: string;
    computerGeneration: number;
    hostRole?: string;
  }>,
) {
  return {
    model: "gpt-6-astra" as const,
    transport: "codex-native-agent/spawn-prompt-sha256-v1" as const,
    authorityRole: "critic" as const,
    hostRole: "default",
    delegationDigest: "d".repeat(64),
    parentThreadSha256: "e".repeat(64),
    childThreadSha256: "f".repeat(64),
    boundedRunning: true as const,
    modelTurnsSubmitted: 1 as const,
    fallbackAllowed: false as const,
    descendantCount: 0 as const,
    resultRefProtocol: "codex-app-server" as const,
    resultRetention: "durable" as const,
    parentDelivery: "acknowledged" as const,
    workspaceEnforcement: "verified" as const,
    verifiedAt: "2026-09-16T10:00:00.000Z",
    ...bound,
  };
}
