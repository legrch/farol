import type { BrowserWindow } from "electron";
import type { ChatGptRoute } from "../chatgpt/route";
import type { connectorVerificationProof as connectorVerificationProofReader } from "./proof";
import type { ProductConfigurationService } from "../configuration/product";
import type { SecureMcpConnectorRuntime } from "./remote";
import { selectedConnectorApp } from "../ipc/configuration/selected";
import {
  ProductConfigurationResultSchema,
  type ProductConfigurationResult,
  type ProductSettings,
} from "../ipc/configuration/contract";
import {
  ConnectionCheckRefusal,
  type ConnectionCheckCode,
  claimRefusal,
  connectionCheckDigest,
  runExplicitConnectionCheck,
  type ConnectionCheckCommandResult,
  type ExplicitConnectionCheck,
} from "./connection";
import type {
  ComputerCustodyEvidence,
  ComputerCustodyScope,
} from "../bridge/wire";
import type { DesktopGoCore } from "../core/host";
import type { DesktopAdmission } from "../host/admission";
import type { connectorSupervisor } from "./supervisor";

// Checking the attached connector: the attachment proof that publishes the
// Setup result and the explicit connection check around Go's one claim. Main
// keeps every owner; each `let` there is a late getter here, read afresh across
// every await, and the admission reservations are the owner's own object. A
// check whose reply is lost is observed again from its original receipt and is
// never sent or published a second time.

type Supervisor = ReturnType<typeof connectorSupervisor>;

export type ConnectorAppVerificationBinding = Readonly<{
  tunnelId: string;
  connectorGeneration: number;
  computerGeneration: number;
  runtimeGeneration: string;
  challengeSha256: string;
  buildId: string;
  workspaceId: string | null;
  appName?: string;
}>;

// The binding as Go's owner of the app verification reads it.
export function connectorAppScope(binding: ConnectorAppVerificationBinding) {
  return {
    tunnelId: binding.tunnelId,
    connectorGeneration: String(binding.connectorGeneration),
    computerGeneration: String(binding.computerGeneration),
    runtimeGeneration: binding.runtimeGeneration,
    challengeSha256: binding.challengeSha256,
    buildId: binding.buildId,
    ...(binding.workspaceId === null
      ? {}
      : { workspaceId: binding.workspaceId }),
    ...(binding.appName === undefined ? {} : { appName: binding.appName }),
  };
}

// The scope that Go names, as the desktop keeps it.
export function connectorAppBinding(
  scope: ComputerCustodyScope,
): ConnectorAppVerificationBinding {
  return {
    tunnelId: scope.tunnelId,
    connectorGeneration: Number(scope.connectorGeneration),
    computerGeneration: Number(scope.computerGeneration),
    runtimeGeneration: scope.runtimeGeneration,
    challengeSha256: scope.challengeSha256,
    buildId: scope.buildId,
    workspaceId: scope.workspaceId ?? null,
    ...(scope.appName === undefined ? {} : { appName: scope.appName }),
  };
}

// The attachment that Go recorded, as the window is told of it.
export function connectorAttached(
  result: ProductConfigurationResult,
  attached: ComputerCustodyEvidence,
): ProductConfigurationResult {
  return ProductConfigurationResultSchema.parse({
    ...result,
    evidence: {
      kind: "connector.attachment",
      runtimeGeneration: attached.runtimeGeneration,
      computerGeneration: Number(attached.computerGeneration),
      workspaceId: attached.workspaceId ?? null,
      challengeSha256: attached.challengeSha256,
      receiptSha256: attached.receiptSha256,
    },
  });
}

export type ConnectorCheckPorts = Readonly<{
  configuration: () => ProductConfigurationService | null;
  secureMcpConnectorRuntime: () => SecureMcpConnectorRuntime | null;
  desktopGoCore: () => DesktopGoCore | null;
  chatGptRoute: () => ChatGptRoute | null;
  window: () => Pick<BrowserWindow, "isDestroyed"> | null;
  selectedTaskId: () => string;
  liveTaskRoutes: Pick<Map<string, ChatGptRoute>, "get">;
  desktopAdmission: Pick<
    DesktopAdmission,
    | "occupied"
    | "closed"
    | "reserveAdmitted"
    | "quitInProgress"
    | "installedUpdateAdmission"
  >;
  buildIdentity: Readonly<{ buildId: string }>;
  connectorVerificationProof: typeof connectorVerificationProofReader;
  configurationFailure: (
    code: Extract<ProductConfigurationResult, { ok: false }>["error"],
  ) => ProductConfigurationResult;
  embeddedBrowserEnabled: () => boolean;
  connectorConnection: Pick<Supervisor["connectorConnection"], "sample">;
  currentConnectionStatus: Supervisor["currentConnectionStatus"];
}>;

export function createConnectorCheck(ports: ConnectorCheckPorts) {
  const {
    configuration,
    secureMcpConnectorRuntime,
    desktopGoCore,
    chatGptRoute,
    window,
    selectedTaskId,
    liveTaskRoutes,
    desktopAdmission,
    buildIdentity,
    connectorVerificationProof,
    configurationFailure,
    embeddedBrowserEnabled,
    connectorConnection,
    currentConnectionStatus,
  } = ports;

  // The command `connector.check-attachment`. Go records the attachment: it
  // reads the current slot's proof and writes the one change under its own rules.
  async function checkSecureMcpAttachment(): Promise<ProductConfigurationResult> {
    if (!configuration() || !secureMcpConnectorRuntime()) {
      return configurationFailure("SETTINGS_UNAVAILABLE");
    }
    if (desktopAdmission.occupied("connector-task")) {
      return configurationFailure("CONNECTOR_ALREADY_RUNNING");
    }
    const connectorAdmission =
      desktopAdmission.reserveAdmitted("connector-task");
    try {
      return await recordSecureMcpAttachment();
    } finally {
      connectorAdmission.release();
    }
  }

  async function recordSecureMcpAttachment(): Promise<ProductConfigurationResult> {
    const config = configuration();
    const runtime = secureMcpConnectorRuntime();
    if (!config || !runtime) {
      return configurationFailure("SETTINGS_UNAVAILABLE");
    }
    const { result, answer } = await config.custody("attach", {});
    if (!result.ok) return ProductConfigurationResultSchema.parse(result);
    const attached = answer.evidence;
    if (!attached) return configurationFailure("CONNECTOR_ATTACHMENT_INVALID");
    return connectorAttached(result, attached);
  }

  // Explicit connection checks and already-attached Setup verification share the
  // Go-owned dispatch/receipt contract. Startup, Deep Test and separate-app
  // recovery never invoke it.
  async function testConnectionCommand(
    command: ExplicitConnectionCheck,
    origin: "selected-task" | "setup" = "selected-task",
  ): Promise<ProductConfigurationResult> {
    const core = desktopGoCore();
    const config = configuration();
    if (!core || !config)
      return configurationFailure("CONNECTION_CHECK_HOST_NOT_READY");
    // Go's first claim supersedes every unsettled earlier attempt as unknown.
    // Admission is therefore checked and reserved synchronously BEFORE that
    // claim: a second check while one is live (for example after a renderer
    // reload) is refused here and never reaches Go to settle the live one.
    if (
      desktopAdmission.occupied("chatgpt-task") ||
      desktopAdmission.occupied("connector-task")
    )
      return configurationFailure("CHATGPT_TASK_IN_PROGRESS");
    const chatAdmission = desktopAdmission.reserveAdmitted("chatgpt-task");
    const connectorAdmission = desktopAdmission.reserveAdmitted(
      "connector-task",
      origin !== "setup" ? "manual-diagnostic" : null,
    );
    // The result can be published while ChatGPT is still answering: the check
    // verifies as soon as the connector receipt exists. The Send is never
    // cancelled, so both admissions stay held until it settles (bounded by the
    // route's own deadline) and no other task can overlap the running turn.
    const turn: { sends: number; settle?: () => void } = { sends: 0 };
    const sendsSettled = new Promise<void>((resolve) => {
      turn.settle = resolve;
    });
    try {
      // Go holds tasks off while it stops the connector: then nothing is claimed.
      const refused = await chatAdmission.refusal();
      if (refused) return configurationFailure(refused);
      return await runReservedCheck(command, origin, core, config, turn);
    } finally {
      const release = () => {
        chatAdmission.release();
        connectorAdmission.release();
        void connectorConnection
          .sample()
          .then(currentConnectionStatus)
          .catch(() => undefined);
      };
      if (turn.sends === 0) release();
      else void sendsSettled.then(release);
    }
  }

  async function runReservedCheck(
    command: ExplicitConnectionCheck,
    origin: "selected-task" | "setup",
    core: DesktopGoCore,
    config: ProductConfigurationService,
    turn: { sends: number; settle?: () => void },
  ): Promise<ProductConfigurationResult> {
    // An owner's own toolbar check is a manual diagnostic: it must not
    // flip the sidebar to "Checking connection…". Setup keeps its state.
    let outcome: ConnectionCheckCommandResult;
    function refusePrerequisites(
      reason: string,
      code: ConnectionCheckCode = "CONNECTION_CHECK_PREREQUISITES_REQUIRED",
    ): never {
      console.error(`FAROL_CONNECTION_CHECK_REFUSED ${reason}`);
      throw new ConnectionCheckRefusal(code);
    }
    // What this process alone knows: its own state, the ChatGPT page and the
    // settings it shows. It is named before any cause of the connector.
    function host() {
      if (
        !embeddedBrowserEnabled() ||
        desktopAdmission.closed() ||
        desktopGoCore() !== core ||
        configuration() !== config ||
        (selectedTaskId() ?? "") !== command.taskId
      ) {
        return refusePrerequisites(
          `host embedded=${embeddedBrowserEnabled()} quit=${desktopAdmission.quitInProgress} update=${desktopAdmission.installedUpdateAdmission} core=${desktopGoCore() === core} config=${configuration() === config} task=${selectedTaskId() ?? ""}/${command.taskId}`,
          "CONNECTION_CHECK_HOST_NOT_READY",
        );
      }
      const route =
        origin !== "setup" && command.taskId
          ? liveTaskRoutes.get(command.taskId)
          : chatGptRoute();
      const owner = window();
      if (!route || !owner || owner.isDestroyed()) {
        return refusePrerequisites(
          `document route=${Boolean(route)} owner=${Boolean(owner)} destroyed=${owner?.isDestroyed() ?? true}`,
        );
      }
      const snapshot = config.snapshot();
      if (snapshot.status !== "ready") {
        return refusePrerequisites(
          `settings status=${snapshot.status}`,
          "CONNECTION_CHECK_HOST_NOT_READY",
        );
      }
      return { route, settings: snapshot.settings };
    }
    // What this process sees of the connector, for the log alone: Go judged it.
    function seen(settings: ProductSettings): string {
      const connector = settings.connectors.secureMcp;
      const runtime = connector.runtime;
      const live = secureMcpConnectorRuntime();
      return `app=${selectedConnectorApp(connector) !== null} tunnel=${connector.tunnelId !== null} state=${runtime?.state ?? "missing"} build=${runtime?.buildId === buildIdentity.buildId} computer=${runtime?.computerGeneration === settings.computer.generation} connector=${runtime?.connectorGeneration === connector.generation} running=${live?.isRunning() ?? "missing"} unresolved=${live?.hasUnresolvedEffect() ?? "missing"}`;
    }
    {
      outcome = await runExplicitConnectionCheck(
        command,
        {
          claim: async (input) => {
            try {
              return await core.claimConnectionCheck(input);
            } catch (error) {
              const cause = claimRefusal(error);
              if (cause)
                console.error(
                  `FAROL_CONNECTION_CHECK_REFUSED runtime ${cause} ${seen(host().settings)}`,
                );
              throw error;
            }
          },
          prepare: (input) => core.prepareConnectionCheck(input),
          advance: (input) => core.advanceConnectionCheck(input),
          observe: (id) => core.observeConnectionCheck(id),
          lost: () => !core.backendAvailable,
        },
        async () => {
          // This callback is reached only after FIRST durable admission. A replay
          // observes its original Go result without rebinding to today's page.
          // Desktop admission is already reserved for this command above.
          // A saved sign-in checkpoint is not the page. Ping sends from the
          // live ChatGPT document; prepareConnectorCheckDocument still requires
          // that document to read as signed in.
          const { route, settings } = host();
          const connector = settings.connectors.secureMcp;
          const { runtime, tunnelId } = connector;
          const appName = selectedConnectorApp(connector);
          const observed = await core.observeComputerConnectorVerification();
          const proof = connectorVerificationProof(observed);
          const { challenge } = connector;
          // Go found all of these in the settings it holds: the ones shown here
          // are older. The preparation judges the challenge itself.
          if (
            appName === null ||
            tunnelId === null ||
            !runtime ||
            (!proof && !challenge)
          )
            return refusePrerequisites(
              `settings behind ${seen(settings)}`,
              "CONNECTION_CHECK_HOST_NOT_READY",
            );
          const challengeSha256 =
            proof?.receipt.challengeSha256 ?? challenge!.challengeSha256;
          return {
            selection: {
              mode: proof ? ("status" as const) : ("bootstrap" as const),
              appName,
              model: "temporary-instant" as const,
              tunnelId,
              computerGeneration: String(settings.computer.generation),
              challengeDigest: challengeSha256,
              ...(proof ? {} : { challenge: challenge!.value }),
            },
            // Ping binds no document. Opening a fresh Temporary chat is a best
            // effort that leaves the owner's draft in the old document; when it
            // fails the check goes on in whatever chat is current, and a draft
            // that is still in the composer is the one thing that stops it.
            prepareDocument: async () => {
              // Never navigate away from an unsent draft or attachment: the
              // owner's text would be lost. Nothing is sent and nothing is
              // cleared; only an empty composer leads to a fresh chat.
              if (await route.composerHoldsContent(appName))
                throw new ConnectionCheckRefusal(
                  "CHATGPT_COMPOSER_DRAFT_PRESENT",
                );
              try {
                await route.openTemporaryChat();
              } catch {
                // The current chat is used.
              }
              return {
                documentDigest: connectionCheckDigest(
                  route.captureConnectionCheckDocument()?.identity ??
                    "current-chat",
                ),
              };
            },
            send: (prompt, observer) => {
              turn.sends += 1;
              const sent = route.runReadonlyTask(
                prompt,
                [],
                observer,
                "temporary-instant",
                { name: appName },
              );
              const done = () => {
                turn.sends -= 1;
                if (turn.sends === 0) turn.settle?.();
              };
              sent.then(done, done);
              return sent;
            },
          };
        },
      );
    }
    if (outcome.state !== "verified") return configurationFailure(outcome.code);
    let unverified = false;
    if (!outcome.retained) {
      // Go recorded the attachment, or did not, before it ended the check: what
      // it wrote is shown first.
      await config.refresh();
      if (
        desktopGoCore() !== core ||
        configuration() !== config ||
        outcome.attachment === "changed"
      )
        return configurationFailure("CONNECTION_CHECK_OUTCOME_UNKNOWN");
      // The test ran, so a record that was not saved is no refusal of it.
      if (outcome.attachment === "unsaved")
        return configurationFailure("SETTINGS_WRITE_FAILED");
      unverified = outcome.attachment === "unverified";
    }
    return ProductConfigurationResultSchema.parse({
      ok: true,
      snapshot: config.snapshot(),
      evidence: {
        kind: "connector.connection-check",
        operationId: command.operationId,
        receiptSha256: outcome.receiptDigest,
        retained: outcome.retained,
        ...(unverified ? { attachmentRecorded: false } : {}),
        ...(outcome.steps ? { steps: outcome.steps } : {}),
      },
    });
  }

  return { checkSecureMcpAttachment, testConnectionCommand };
}
