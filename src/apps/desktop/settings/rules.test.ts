import { describe, expect, it } from "vitest";
import type { ProductSettings } from "../../../pkg/product-settings/contract";
import {
  connectorConfigured,
  defaultSettings,
  pendingAgentReadiness,
  pendingConnectorReadiness,
  readiness,
  settingsError,
  withoutRecovery,
} from "./rules";
import { ownerSettingsComputerApproval } from "../../../../tests/support/approval";

const COMPUTER_ID = "5f7c2b0e-3a1d-4e8b-9c6a-0d4f1e2b3a45";
const sha = (digit: string): string => digit.repeat(64);

const fresh = (): ProductSettings => defaultSettings(() => COMPUTER_ID);

const withWorkspace = (
  settings: ProductSettings,
  rootIdentity?: { device: string; inode: string },
): ProductSettings => ({
  ...settings,
  computer: {
    ...settings.computer,
    workspaces: [
      {
        workspaceId: "workspace-1",
        root: "/Users/example/project",
        label: "Project",
        access: "read",
        excludedPaths: [],
        ...(rootIdentity ? { rootIdentity } : {}),
      },
    ],
  },
});

const withComputerVerification = (
  settings: ProductSettings,
): ProductSettings => ({
  ...settings,
  setup: {
    ...settings.setup,
    computer: {
      ...settings.setup.computer,
      configured: true,
      reachable: "reachable",
      needsAction: null,
      verified: {
        profile: "computer.local.read/1",
        runtimeGeneration: "runtime-1",
        buildId: sha("c"),
        protocol: "readonly-workspace/1",
        configRevision: settings.computer.generation,
        workspaceId: "workspace-1",
        verifiedAt: "2026-09-01T00:00:00.000Z",
      },
    },
  },
});

describe("settingsError", () => {
  it.each(["CONFIG_RENAME_REQUIRED", "SETTINGS_CORRUPT", "SETTINGS_UNSAFE"])(
    "keeps the classified code %s",
    (code) => {
      expect(settingsError(new Error(code))).toEqual({
        status: "error",
        error: code,
      });
    },
  );

  it("reports every other failure as an unreadable store", () => {
    expect(settingsError(new Error("EIO"))).toEqual({
      status: "error",
      error: "SETTINGS_READ_FAILED",
    });
    expect(settingsError("not an error")).toEqual({
      status: "error",
      error: "SETTINGS_READ_FAILED",
    });
  });
});

describe("readiness helpers", () => {
  it("starts a step unverified, unreachable-unknown and needing action", () => {
    expect(readiness("Do it.")).toEqual({
      visited: false,
      skipped: false,
      configured: false,
      reachable: "unknown",
      verified: null,
      needsAction: "Do it.",
      unavailable: null,
      outcomeUnknown: false,
    });
  });

  it("drops only the recovery record", () => {
    const step = {
      ...readiness("x"),
      recovery: { kind: "agent-rejoin" },
    } as unknown as ProductSettings["setup"]["verify"];
    const stripped = withoutRecovery(step);
    expect("recovery" in stripped).toBe(false);
    expect(stripped.needsAction).toBe("x");
  });

  it("withdraws agent evidence and clears an unknown outcome", () => {
    const previous = {
      ...readiness("old"),
      configured: true,
      reachable: "reachable",
      outcomeUnknown: true,
    } as ProductSettings["setup"]["verify"];
    expect(
      pendingAgentReadiness(previous, "Run the check.", false),
    ).toMatchObject({
      configured: false,
      reachable: "unknown",
      verified: null,
      needsAction: "Run the check.",
      unavailable: null,
      outcomeUnknown: false,
    });
  });
});

describe("defaultSettings", () => {
  it("builds a valid first-run document from the supplied id", () => {
    const settings = fresh();
    expect(settings.computer.computerId).toBe(COMPUTER_ID);
    expect(settings).toMatchObject({
      revision: 1,
      computer: { generation: 1, commands: "none", workspaces: [] },
      connectors: { secureMcp: { generation: 1, credential: "missing" } },
      setup: { journey: { currentStep: "chatgpt", dismissed: false } },
    });
  });
});

describe("connector rules", () => {
  const secure = (
    patch: Partial<ProductSettings["connectors"]["secureMcp"]>,
  ): ProductSettings["connectors"]["secureMcp"] => ({
    ...fresh().connectors.secureMcp,
    ...patch,
  });

  it("is configured only with a client, a tunnel and a stored credential", () => {
    const client = {
      executablePath: "/opt/tunnel-client",
      executableSha256: sha("a"),
      version: "0.0.14",
      protocol: "openai-tunnel-client/v1",
    } as ProductSettings["connectors"]["secureMcp"]["tunnelClient"];
    expect(connectorConfigured(secure({}))).toBe(false);
    expect(
      connectorConfigured(
        secure({ tunnelClient: client, tunnelId: "t", credential: "stored" }),
      ),
    ).toBe(true);
    expect(
      connectorConfigured(
        secure({ tunnelClient: client, tunnelId: "t", credential: "missing" }),
      ),
    ).toBe(false);
  });

  it("names the next action in order", () => {
    const previous = fresh().setup.connect;
    expect(pendingConnectorReadiness(previous, secure({})).needsAction).toBe(
      "Choose the verified tunnel-client executable.",
    );
    expect(
      pendingConnectorReadiness(previous, secure({}), "Custom.").needsAction,
    ).toBe("Custom.");
  });

  it("keeps a setup-level fence that no app check owns", () => {
    const previous = { ...fresh().setup.connect, outcomeUnknown: true };
    expect(pendingConnectorReadiness(previous, secure({})).outcomeUnknown).toBe(
      true,
    );
    expect(
      pendingConnectorReadiness(previous, secure({}), "Custom.").outcomeUnknown,
    ).toBe(true);
  });

  it("derives the fence from the app check when nothing else holds it", () => {
    const previous = fresh().setup.connect;
    expect(pendingConnectorReadiness(previous, secure({})).outcomeUnknown).toBe(
      false,
    );
    expect(
      pendingConnectorReadiness(
        previous,
        secure({ appVerificationPending: true }),
      ).outcomeUnknown,
    ).toBe(true);
  });

      });

