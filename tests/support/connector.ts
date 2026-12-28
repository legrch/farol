// Settings facts for the golden rows of the connector rules: the values the Go
// rules read, under the names they use, and the full ProductSettings document
// the TypeScript owners need around them.
import { defaultSettings } from "../../apps/desktop/configuration/rules";
import {
  ProductSettingsSchema,
  type ProductSettings,
} from "../../apps/desktop/ipc/configuration/contract";

export type Connector = ProductSettings["connectors"]["secureMcp"];
export type Connect = ProductSettings["setup"]["connect"];
export type Verification = ProductSettings["setup"]["computer"]["verified"];

type Saved = ProductSettings["computer"]["workspaces"][number];
/**
 * The document gives a folder without `rootIdentity` one, which Go does not see:
 * a row whose rule reads the identity states it, null for a folder saved
 * without.
 */
export type Folder = Readonly<{
  workspaceId: string;
  rootIdentity?: Saved["rootIdentity"] | null;
  accessCheck?: Saved["accessCheck"];
}>;

/** The settings facts both sides read, in the names the Go rules use. */
export type Facts = Readonly<{
  revision: number;
  computer: Readonly<{
    generation: number;
    workspaces: readonly Folder[];
    verified: Verification;
  }>;
  connector: Connector;
  connect: Connect;
}>;

export const NOW = "2026-12-23T10:00:00.000Z";
export const EARLIER = "2026-12-22T09:00:00.000Z";
export const uuid = "12345678-1234-4234-8234-123456789abc";
export const workspaceId = "32345678-1234-4234-8234-123456789abc";
export const otherWorkspaceId = "42345678-1234-4234-8234-123456789abc";
export const challengeValue = "22345678-1234-4234-8234-123456789abc";
export const sha = (character: string) => character.repeat(64);
export const RUNTIME = sha("1");
export const BUILD = sha("2");
export const RECEIPT = sha("3");
// sha256 of challengeValue, as withSecureMcpChallenge computes it.
export const CHALLENGE =
  "eb4b9770929a2b4263749867d680da9894e6c27b9c1bef026d09054c721e6c57";

export const client = {
  executablePath: "/fixture/bin/tunnel-client",
  executableSha256: sha("a"),
  version: "1.2.3",
  protocol: "openai-tunnel-client/v1",
} as const;
export const app = {
  name: "Farol Computer",
  tunnelId: "tunnel-1",
  connectorGeneration: 2,
};

export const runtime = (overrides: Record<string, unknown> = {}) => ({
  state: "ready" as const,
  connectorGeneration: 2,
  runtimeGeneration: RUNTIME,
  computerGeneration: 1,
  buildId: BUILD,
  observedAt: EARLIER,
  ...overrides,
});
export const unknownRuntime = () => runtime({ state: "outcome_unknown" });
export const challenge = (overrides: Record<string, unknown> = {}) => ({
  value: challengeValue,
  challengeSha256: CHALLENGE,
  runtimeGeneration: RUNTIME,
  computerGeneration: 1,
  buildId: BUILD,
  preparedAt: EARLIER,
  ...overrides,
});
export const attachment = (overrides: Record<string, unknown> = {}) => ({
  tunnelId: "tunnel-1",
  workspaceId: null,
  connectorGeneration: 2,
  runtimeGeneration: RUNTIME,
  computerGeneration: 1,
  buildId: BUILD,
  challengeSha256: CHALLENGE,
  receiptSha256: RECEIPT,
  verifiedAt: EARLIER,
  ...overrides,
});
export const verification = (overrides: Record<string, unknown> = {}) => ({
  profile: "farol",
  configRevision: 2,
  workspaceId: null,
  runtimeGeneration: RUNTIME,
  buildId: BUILD,
  protocol: client.protocol,
  verifiedAt: EARLIER,
  ...overrides,
});
export const computerCheck = (overrides: Record<string, unknown> = {}) =>
  verification({ configRevision: 1, workspaceId, ...overrides });

export type Change = Readonly<{
  revision?: number;
  computer?: Partial<Facts["computer"]>;
  connector?: Partial<Connector>;
  connect?: Partial<Connect>;
}>;

export function facts(base: Facts, ...changes: Change[]): Facts {
  return changes.reduce<Facts>(
    (current, change) => ({
      revision: change.revision ?? current.revision,
      computer: { ...current.computer, ...change.computer },
      connector: { ...current.connector, ...change.connector },
      connect: { ...current.connect, ...change.connect },
    }),
    base,
  );
}

export const defaults = defaultSettings(() => uuid);
export const empty: Facts = {
  revision: 1,
  computer: { generation: 1, workspaces: [], verified: null },
  connector: defaults.connectors.secureMcp,
  connect: defaults.setup.connect,
};
export const configured = facts(empty, {
  revision: 5,
  connector: {
    generation: 2,
    tunnelId: "tunnel-1",
    tunnelClient: { ...client, verifiedAt: EARLIER },
    credential: "stored",
  },
});
export const ready = facts(configured, { connector: { runtime: runtime() } });
export const challenged = facts(ready, {
  connector: { challenge: challenge() },
});
export const attached = facts(ready, {
  connector: {
    attachment: attachment(),
    lastVerifiedAttachment: attachment(),
  },
  connect: {
    visited: true,
    configured: true,
    reachable: "reachable",
    verified: verification(),
    needsAction: null,
  },
});
// The only proof an older profile holds: a live attachment with no copy.
export const unkept = facts(attached, {
  connector: { lastVerifiedAttachment: null },
});
export const unknownFlag = { connect: { outcomeUnknown: true } };
export const unknownProcess: Change = {
  connector: { runtime: unknownRuntime() },
  connect: { outcomeUnknown: true },
};
export const pendingApp: Change = {
  connector: { appVerificationPending: true },
  connect: { outcomeUnknown: true },
};
export const folders = {
  computer: {
    workspaces: [{ workspaceId }],
    verified: computerCheck(),
  },
};

export function product(value: Facts): ProductSettings {
  return ProductSettingsSchema.parse({
    ...defaults,
    revision: value.revision,
    computer: {
      ...defaults.computer,
      generation: value.computer.generation,
      workspaces: value.computer.workspaces.map((folder, index) => {
        const identity =
          folder.rootIdentity === undefined
            ? { device: "1", inode: String(index + 2) }
            : folder.rootIdentity;
        return {
          workspaceId: folder.workspaceId,
          root: `/fixture/workspaces/${index}`,
          label: `Folder ${index}`,
          access: "read",
          excludedPaths: [],
          ...(identity === null ? {} : { rootIdentity: identity }),
          ...(folder.accessCheck === undefined
            ? {}
            : { accessCheck: folder.accessCheck }),
        };
      }),
    },
    connectors: { secureMcp: value.connector },
    setup: {
      ...defaults.setup,
      computer: {
        ...defaults.setup.computer,
        verified: value.computer.verified,
      },
      connect: value.connect,
    },
  });
}
