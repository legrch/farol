import type { BrowserWindow, MessageBoxOptions } from "electron";
import type { ChatGptRoute } from "../chatgpt/route";
import { currentConnectorAttachment } from "./wait";
import type {
  confirmSeparateAppVerificationAttempt,
  SeparateAppVerification,
} from "./attempt";
import type { connectorVerificationProof } from "./proof";
import type { ProductConfigurationService } from "../configuration/product";
import type { SecureMcpConnectorRuntime } from "./remote";
import { channels } from "../ipc/channels";
import { connectorWorkspaceSelection } from "../ipc/configuration/choice";
import type {
  ProductConfigurationResult,
  SeparateAppVerificationScope,
} from "../ipc/configuration/contract";
import type { prepareConnectorCheckDocument } from "../browser/readiness";
import { validate, type ComputerCheckPage } from "../bridge/wire";
import type { CustodyCalls } from "../bridge/computer/settings";
import type {
  ComputerCustodyBegun,
  ComputerCustodySeparateScope,
} from "../bridge/wire";
import type { DesktopGoCore } from "../core/host";
import type { DesktopAdmission } from "../host/admission";
import {
  connectorAppBinding,
  connectorAppScope,
  connectorAttached,
  type ConnectorAppVerificationBinding,
} from "./check";
import type { createConnectorPing } from "./ping";
import type { connectorSupervisor } from "./supervisor";

// Verifying the ChatGPT app or connector attachment for the one Secure MCP
// connector. Main keeps every
// owner; each `let` there is a late getter here, read afresh after every await
// at the same place the original read it. A connection that is already attached gets
// a Ping; a first verification reserves both task
// routes before its first await, asks Go whether it may begin and after each
// long wait whether it may go on, claims Go's one Send of the challenge before
// it sends, and sends at most one ChatGPT message, with Go's text. A refusal
// before that claim sends nothing. The page is followed until its answer stands
// or the receipt is there; then Go waits for the receipt and records it, asked
// once. Nothing is sent a second time.

type Supervisor = ReturnType<typeof connectorSupervisor>;
type Ping = ReturnType<typeof createConnectorPing>;

// A settings question has a deadline even when its owner never answers.
function bounded<T>(question: Promise<T>): Promise<T> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  return Promise.race([
    question,
    new Promise<never>((_, reject) => {
      timer = setTimeout(
        () => reject(new Error("lost verification answer")),
        2000,
      );
    }),
  ]).finally(() => clearTimeout(timer));
}

// What the page answered, in the words the wire admits. Unknown page codes
// carry no text across the bridge.
export function checkPage(
  state: string,
  code: string | null | undefined,
  acknowledged: boolean,
): ComputerCheckPage {
  const page = { state, acknowledged, ...(code ? { code } : {}) };
  if (validate("ComputerCheckPage", page)) return page as ComputerCheckPage;
  const bare = { state, acknowledged };
  return validate("ComputerCheckPage", bare)
    ? (bare as ComputerCheckPage)
    : { state: "threw", acknowledged };
}

type Failure = Extract<ProductConfigurationResult, { ok: false }>["error"];

function separateScope(
  scope: SeparateAppVerificationScope,
): ComputerCustodySeparateScope {
  return {
    tunnelId: scope.tunnelId,
    appName: scope.appName,
    connectorGeneration: String(scope.connectorGeneration),
    computerGeneration: String(scope.computerGeneration),
    runtimeGeneration: scope.runtimeGeneration,
    challengeSha256: scope.challengeSha256,
    buildId: scope.buildId,
    ...(scope.workspaceId === null ? {} : { workspaceId: scope.workspaceId }),
  };
}

export type ConnectorVerifyPorts = Readonly<{
  configuration: () => Pick<
    ProductConfigurationService,
    "snapshot" | "custody" | "confirm"
  > | null;
  chatGptRoute: () => ChatGptRoute | null;
  secureMcpConnectorRuntime: () => SecureMcpConnectorRuntime | null;
  desktopGoCore: () => Pick<
    DesktopGoCore,
    "observeComputerConnectorVerification"
  > | null;
  window: () => BrowserWindow | null;
  desktopAdmission: Pick<
    DesktopAdmission,
    "occupied" | "closed" | "reserveAdmitted"
  >;
  buildIdentity: Readonly<{ buildId: string }>;
  runtimeEnvironment: string;
  randomUUID: () => string;
  configurationFailure: (code: Failure) => ProductConfigurationResult;
  embeddedBrowserEnabled: () => boolean;
  chatGptTaskAdmissionReady: () => boolean;
  showMessageBox: (
    window: BrowserWindow,
    options: MessageBoxOptions,
  ) => Promise<Readonly<{ response: number }>>;
  connectorPing: () => Pick<Ping, "ping">;
  connectorConnection: Pick<Supervisor["connectorConnection"], "sample">;
  currentConnectionStatus: Supervisor["currentConnectionStatus"];
  connectorVerificationProof: typeof connectorVerificationProof;
  confirmSeparateAppVerificationAttempt: typeof confirmSeparateAppVerificationAttempt;
  prepareConnectorCheckDocument: typeof prepareConnectorCheckDocument;
}>;

export function createConnectorVerify(ports: ConnectorVerifyPorts) {
  const {
    configuration,
    chatGptRoute,
    secureMcpConnectorRuntime,
    desktopGoCore,
    window,
    desktopAdmission,
    buildIdentity,
    runtimeEnvironment,
    randomUUID,
    configurationFailure,
    embeddedBrowserEnabled,
    chatGptTaskAdmissionReady,
    showMessageBox,
    connectorPing,
    connectorConnection,
    currentConnectionStatus,
    connectorVerificationProof,
    confirmSeparateAppVerificationAttempt,
    prepareConnectorCheckDocument,
  } = ports;

  // Whether a check may go on, as Go judges it over the saved settings: what it
  // is over and its one text, or why not. An answer that is lost, or that names
  // no scope, is never a yes.
  async function begin(
    body: CustodyCalls["begin"],
  ): Promise<(ComputerCustodyBegun & { appName: string }) | Failure> {
    try {
      const { result, answer } = await configuration()!.custody("begin", body);
      if (!result.ok) return result.error;
      const appName = answer.begun?.scope.appName;
      if (answer.begun && appName) return { ...answer.begun, appName };
    } catch {
      // Nothing was asked for that could have happened.
    }
    return "CONNECTOR_APP_VERIFICATION_STATE_UNAVAILABLE";
  }

  // Bootstrap and separate-app recovery retain their existing challenge workflow.
  // A connection that is already attached is only pinged.
  async function verifySecureMcpApp(
    separate?: SeparateAppVerificationScope,
  ): Promise<ProductConfigurationResult> {
    if (!embeddedBrowserEnabled()) {
      return configurationFailure("CONNECTOR_APP_VERIFICATION_UNAVAILABLE");
    }
    if (!configuration() || !chatGptRoute() || !secureMcpConnectorRuntime()) {
      return configurationFailure("SETTINGS_UNAVAILABLE");
    }
    if (
      desktopAdmission.occupied("chatgpt-task") ||
      desktopAdmission.occupied("connector-task")
    ) {
      return configurationFailure("CHATGPT_TASK_IN_PROGRESS");
    }
    const verificationCore = desktopGoCore();
    if (!verificationCore)
      return configurationFailure("CONNECTOR_APP_VERIFICATION_NOT_READY");
    const initial = configuration()!.snapshot();
    if (!separate && initial.status === "ready") {
      const workspaceId = connectorWorkspaceSelection(initial.settings);
      if (
        workspaceId !== undefined &&
        currentConnectorAttachment(
          initial.settings,
          buildIdentity.buildId,
          workspaceId,
        )
      )
        return connectorPing().ping(randomUUID());
    }
    // Reserve both routes before the first await so concurrent IPC calls cannot
    // both pass the check and race to claim or release the same verification.
    const chatAdmission = desktopAdmission.reserveAdmitted("chatgpt-task");
    const connectorAdmission =
      desktopAdmission.reserveAdmitted("connector-task");
    let expectedBinding: ConnectorAppVerificationBinding;
    let verificationRoute: ChatGptRoute | null = null;
    try {
      // Go holds tasks off while it stops the connector: then nothing is claimed.
      const refused = await chatAdmission.refusal();
      if (refused) return configurationFailure(refused);
      // Go says what this check is over, or the one cause that keeps it from
      // beginning. The desktop adds only what it alone knows.
      const asked = separate ? { separate: separateScope(separate) } : {};
      const begun = await begin(asked);
      if (typeof begun === "string") return configurationFailure(begun);
      if (!chatGptTaskAdmissionReady() || desktopAdmission.closed())
        return configurationFailure("CONNECTOR_APP_VERIFICATION_NOT_READY");
      const appName = begun.appName;
      const binding = connectorAppBinding(begun.scope);
      const goesOn = () =>
        begin({ scope: connectorAppScope(binding), ...asked });
      expectedBinding = binding;
      let separateAttempt: SeparateAppVerification | undefined;
      if (separate) {
        try {
          // Positive current-Go observation is distinct from absence of an old
          // disk claim. No receipt or unsettled Go verification may be replayed.
          const observed =
            await verificationCore.observeComputerConnectorVerification();
          if (
            observed.receipt !== undefined ||
            observed.catalogueReceipt !== undefined ||
            observed.receiptSha256 !== undefined
          )
            return configurationFailure(
              "CONNECTOR_APP_VERIFICATION_ALREADY_ATTEMPTED",
            );
          if (desktopGoCore() !== verificationCore)
            return configurationFailure(
              "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
            );
          const owner = window();
          if (!owner || owner.isDestroyed())
            return configurationFailure(
              "CONNECTOR_APP_VERIFICATION_OWNER_CONSENT_REQUIRED",
            );
          separateAttempt = await confirmSeparateAppVerificationAttempt(
            { expected: separate, binding: observed.binding },
            {
              current: () =>
                window() === owner &&
                !owner.isDestroyed() &&
                desktopGoCore() === verificationCore,
              confirm: async () => {
                const answer = await showMessageBox(owner, {
                  type: "question",
                  buttons: ["Cancel", "Test in ChatGPT"],
                  defaultId: 0,
                  cancelId: 0,
                  noLink: true,
                  message: "Test this connection in ChatGPT?",
                  detail: `Send one test message using ${appName}. Earlier unconfirmed tests stay in Activity and will not be repeated.`,
                });
                return answer.response === 1;
              },
            },
          );
          // A native prompt can remain open while the runtime changes. Owner
          // consent cannot carry a stale Go binding into a later dispatch.
          const afterConsent =
            await verificationCore.observeComputerConnectorVerification();
          if (
            desktopGoCore() !== verificationCore ||
            Object.entries(separateAttempt.binding).some(
              ([key, value]) =>
                afterConsent.binding[
                  key as keyof typeof afterConsent.binding
                ] !== value,
            )
          )
            return configurationFailure(
              "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
            );
          if (
            afterConsent.receipt !== undefined ||
            afterConsent.catalogueReceipt !== undefined ||
            afterConsent.receiptSha256 !== undefined
          )
            return configurationFailure(
              "CONNECTOR_APP_VERIFICATION_ALREADY_ATTEMPTED",
            );
        } catch (error) {
          if (
            error instanceof Error &&
            (error.message ===
              "CONNECTOR_APP_VERIFICATION_OWNER_CONSENT_REQUIRED" ||
              error.message === "CONNECTOR_APP_VERIFICATION_STATE_CHANGED")
          )
            return configurationFailure(error.message);
          return configurationFailure(
            "CONNECTOR_APP_VERIFICATION_STATE_UNAVAILABLE",
          );
        }
        // The settings may have moved while the owner decided.
        const consented = await goesOn();
        if (typeof consented === "string")
          return configurationFailure(consented);
      }
      // Use the retained browser as a browser. A new temporary document keeps
      // Chromium history, without a second window or a parallel conversation.
      verificationRoute = chatGptRoute()!;
      const preparedDocument = await prepareConnectorCheckDocument(
        verificationRoute,
        () =>
          !desktopAdmission.closed() && desktopGoCore() === verificationCore,
      );
      const attempt = randomUUID();
      let claim: CustodyCalls["clear"]["claim"] = "none";
      let acknowledged = false;
      let permitted = false;
      let dispatched = false;
      const lostReport = (): Failure =>
        claim === "none"
          ? "CONNECTOR_APP_VERIFICATION_BEFORE_SUBMIT_FAILED"
          : "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN";
      const report = async (
        page: CustodyCalls["clear"]["page"],
      ): Promise<Failure | undefined> => {
        if (desktopGoCore() !== verificationCore) return lostReport();
        try {
          const { result: decision, answer } = await bounded(
            configuration()!.custody("clear", {
              scope: connectorAppScope(binding),
              attempt,
              claim,
              page,
            }),
          );
          // A lost RPC is returned as an unknown reply without Go's withdrawal fact.
          if (
            desktopGoCore() !== verificationCore ||
            answer.withdrawn === undefined
          )
            return lostReport();
          return decision.ok ? undefined : decision.error;
        } catch {
          return lostReport();
        }
      };
      if (!preparedDocument.ready) {
        console.warn(
          `FAROL_CONNECTOR_CHECK_PREFLIGHT:${JSON.stringify({ schema: 1, stage: preparedDocument.stage })}`,
        );
        const failure = await report({
          state: "preflight",
          stage: preparedDocument.stage,
          signedOut: !!preparedDocument.signedOut,
          acknowledged: false,
        });
        return configurationFailure(failure ?? lostReport());
      }
      // They may have moved while the page was prepared. This is no permission
      // to send: the claim below judges them again and alone gives it.
      const prepared = await goesOn();
      if (typeof prepared === "string") return configurationFailure(prepared);
      const timingId = runtimeEnvironment === "dev" ? randomUUID() : null;
      const result = await verificationRoute
        .runReadonlyTask(
          prepared.prompt,
          [],
          {
            ...(timingId === null
              ? {}
              : {
                  onConnectorTiming: (event) => {
                    console.warn(
                      `FAROL_CONNECTOR_CHECK_TIMING:${JSON.stringify({ schema: 1, id: timingId, ...event })}`,
                    );
                  },
                }),
            // Whether the receipt of this attempt is here, never whether it may be
            // recorded: Go judges the settings again before it records it.
            readConnectorReceipt: async () => {
              if (claim !== "done") return false;
              const observed =
                await verificationCore.observeComputerConnectorVerification();
              const proof = connectorVerificationProof(observed);
              if (!proof || desktopGoCore() !== verificationCore) return false;
              const { receipt, workspaceId } = proof;
              return (
                receipt.challengeSha256 === binding.challengeSha256 &&
                workspaceId === binding.workspaceId &&
                receipt.binding.buildId === binding.buildId &&
                receipt.binding.connectorGeneration ===
                  String(binding.connectorGeneration)
              );
            },
            onDispatchIntent: async () => {
              if (claim === "done") return;
              if (claim !== "none")
                throw new Error("CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN");
              if (
                desktopAdmission.closed() ||
                desktopGoCore() !== verificationCore
              )
                throw new Error("CONNECTOR_APP_VERIFICATION_STATE_CHANGED");
              // Go judges the binding over the saved document, consumes the
              // challenge and records the check as pending, all before the Send.
              // Only a claim answered done grants it.
              claim = "unknown";
              const { answer } = await configuration()!.custody("claim", {
                attempt,
                scope: connectorAppScope(binding),
                ...(separateAttempt
                  ? {
                      separate: {
                        expected: separateScope(separateAttempt.expected),
                        binding: separateAttempt.binding,
                      },
                    }
                  : {}),
              });
              claim = answer.status;
              if (answer.status !== "done")
                throw new Error(
                  answer.code ?? "CONNECTOR_APP_VERIFICATION_STATE_UNAVAILABLE",
                );
            },
            beforeSend: () => {
              if (
                permitted ||
                claim !== "done" ||
                desktopAdmission.closed() ||
                desktopGoCore() !== verificationCore
              )
                return false;
              permitted = true;
              return true;
            },
            onSendDispatched: () => {
              dispatched = true;
            },
            onSendAcknowledged: () => {
              acknowledged = true;
            },
          },
          "temporary-instant",
          { name: appName },
        )
        .catch(() => ({ state: "threw", code: null }));
      const failure = await report({
        ...checkPage(result.state, result.code, acknowledged),
        dispatched,
      });
      if (failure) return configurationFailure(failure);
    } finally {
      chatAdmission.release();
      connectorAdmission.release();
      // Join any observation started before the fence ended, then take a fresh
      // passive sample. The observer owns identity, expiry and shutdown checks.
      void connectorConnection
        .sample()
        .then(() => connectorConnection.sample())
        .then(currentConnectionStatus)
        .catch(() => undefined);
      // The managed task can temporarily suppress pure page observations. Ask
      // the renderer to read the retained document again after that fence ends.
      try {
        const routeWindow = window();
        if (
          verificationRoute &&
          routeWindow &&
          !routeWindow.isDestroyed() &&
          routeWindow.webContents &&
          !routeWindow.webContents.isDestroyed()
        )
          routeWindow.webContents.send(channels.browserRouteState, {
            state: verificationRoute.loadState(),
          });
      } catch {
        // A closing renderer cannot change the original check result.
      }
    }
    // From here on something may have been sent, and it is never sent again: no
    // refusal is said any more, only a recorded proof or an unknown outcome. Go
    // waits for the proof and judges it with the settings, asked once: what a
    // lost answer or a replaced Go leaves is not known.
    if (desktopGoCore() === verificationCore) {
      try {
        const { result, answer } = await configuration()!.confirm({
          scope: connectorAppScope(expectedBinding),
        });
        if (!result.ok) return configurationFailure(result.error);
        if (answer.evidence) return connectorAttached(result, answer.evidence);
      } catch {
        // The answer is lost.
      }
    }
    return configurationFailure("CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN");
  }
  return { verifySecureMcpApp };
}
