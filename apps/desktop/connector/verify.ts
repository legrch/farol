import type { BrowserWindow, MessageBoxOptions } from "electron";
import type { ChatGptRoute } from "../../../src/apps/desktop/chatgpt/route";
import {
  currentConnectorAttachment,
  type waitForConnectorAppReceipt,
} from "./wait";
import { pageRefusal } from "./connection";
import type {
  confirmSeparateAppVerificationAttempt,
  SeparateAppVerification,
} from "./attempt";
import type { connectorVerificationProof } from "./proof";
import { unrecordedEffect } from "./unrecorded";
import type { ProductConfigurationService } from "../configuration/product";
import type { SecureMcpConnectorRuntime } from "./remote";
import { channels } from "../../../src/pkg/ipc/channels";
import { connectorWorkspaceSelection } from "../../../src/pkg/product-settings/choice";
import type {
  ProductConfigurationResult,
  SeparateAppVerificationScope,
} from "../../../src/pkg/product-settings/contract";
import type { prepareConnectorCheckDocument } from "../browser/readiness";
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
  type ConnectorAppVerificationBinding,
  type createConnectorCheck,
} from "./check";
import type { connectorSupervisor } from "./supervisor";

// Verifying the ChatGPT app or connector attachment for the one Secure MCP
// connector. Main keeps every
// owner; each `let` there is a late getter here, read afresh after every await
// at the same place the original read it. A check that is already attached is
// handed to the connection check; a first verification reserves both task
// routes before its first await, asks Go whether it may begin and after each
// long wait whether it may go on, claims Go's one Send of the challenge before
// it sends, and sends at most one ChatGPT message, with Go's text. A refusal
// before that claim sends nothing, and a lost reply is observed again from its
// original receipt, never sent a second time.

type Supervisor = ReturnType<typeof connectorSupervisor>;
type Check = ReturnType<typeof createConnectorCheck>;

// How long a page's refusal waits for Go to say whether the settings moved.
const questionMillis = 2_000;
// The polls for a receipt between two such questions.
const questionPolls = 5;

// The answer to a question that only names a refusal better: none in time is no.
function soon(question: Promise<boolean>): Promise<boolean> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  return Promise.race([
    question,
    new Promise<boolean>((resolve) => {
      timer = setTimeout(() => resolve(false), questionMillis);
    }),
  ]).finally(() => clearTimeout(timer));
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
    "snapshot" | "custody"
  > | null;
  chatGptRoute: () => ChatGptRoute | null;
  secureMcpConnectorRuntime: () => SecureMcpConnectorRuntime | null;
  desktopGoCore: () => Pick<
    DesktopGoCore,
    "observeComputerConnectorVerification"
  > | null;
  window: () => BrowserWindow | null;
  selectedTaskId: () => string;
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
  connectorCheck: () => Pick<
    Check,
    "testConnectionCommand" | "checkSecureMcpAttachment"
  >;
  connectorConnection: Pick<Supervisor["connectorConnection"], "sample">;
  currentConnectionStatus: Supervisor["currentConnectionStatus"];
  connectorVerificationProof: typeof connectorVerificationProof;
  confirmSeparateAppVerificationAttempt: typeof confirmSeparateAppVerificationAttempt;
  prepareConnectorCheckDocument: typeof prepareConnectorCheckDocument;
  waitForConnectorAppReceipt: typeof waitForConnectorAppReceipt;
}>;

export function createConnectorVerify(ports: ConnectorVerifyPorts) {
  const {
    configuration,
    chatGptRoute,
    secureMcpConnectorRuntime,
    desktopGoCore,
    window,
    selectedTaskId,
    desktopAdmission,
    buildIdentity,
    runtimeEnvironment,
    randomUUID,
    configurationFailure,
    embeddedBrowserEnabled,
    chatGptTaskAdmissionReady,
    showMessageBox,
    connectorCheck,
    connectorConnection,
    currentConnectionStatus,
    connectorVerificationProof,
    confirmSeparateAppVerificationAttempt,
    prepareConnectorCheckDocument,
    waitForConnectorAppReceipt,
  } = ports;

  // Whether Go says that the settings moved from under a check. The question
  // withdraws no mark, and any other answer, a lost one too, says nothing.
  async function settingsMoved(
    binding: ConnectorAppVerificationBinding,
  ): Promise<boolean> {
    try {
      const { answer } = await configuration()!.custody("clear", {
        scope: connectorAppScope(binding),
        separate: true,
      });
      return (
        answer.status === "refused" &&
        answer.code === "CONNECTOR_APP_VERIFICATION_STATE_CHANGED"
      );
    } catch {
      return false;
    }
  }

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
  // Already-attached Setup checks use the same Go owner as the explicit toolbar.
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
        return connectorCheck().testConnectionCommand(
          {
            kind: "connector.test-connection",
            operationId: randomUUID(),
            taskId: selectedTaskId() ?? "",
          },
          "setup",
        );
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
      if (!preparedDocument.ready) {
        console.warn(
          `FAROL_CONNECTOR_CHECK_PREFLIGHT:${JSON.stringify({ schema: 1, stage: preparedDocument.stage })}`,
        );
        return configurationFailure(
          preparedDocument.stage === "binding-invalidated"
            ? "CONNECTOR_APP_VERIFICATION_NOT_READY"
            : preparedDocument.signedOut
              ? "CHATGPT_SIGN_IN_REQUIRED"
              : "CHATGPT_ROUTE_UNAVAILABLE",
        );
      }
      // They may have moved while the page was prepared. This is no permission
      // to send: the claim below judges them again and alone gives it.
      const prepared = await goesOn();
      if (typeof prepared === "string") return configurationFailure(prepared);
      let claimed = false;
      // Whether Go may have marked this check pending: a refused claim marked
      // nothing, and another check's mark is not this one's to withdraw.
      let marked = false;
      const timingId = runtimeEnvironment === "dev" ? randomUUID() : null;
      const result = await verificationRoute.runReadonlyTask(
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
            if (!claimed) return false;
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
            if (claimed) return;
            if (
              desktopAdmission.closed() ||
              desktopGoCore() !== verificationCore
            )
              throw new Error("CONNECTOR_APP_VERIFICATION_STATE_CHANGED");
            // Go judges the binding over the saved document, consumes the
            // challenge and records the check as pending, all before the Send.
            // Only a claim answered done grants it.
            const { answer } = await configuration()!.custody("claim", {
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
            marked = answer.status !== "refused";
            if (answer.status !== "done")
              throw new Error(
                answer.code ?? "CONNECTOR_APP_VERIFICATION_STATE_UNAVAILABLE",
              );
            claimed = true;
          },
        },
        "temporary-instant",
        { name: appName },
      );
      if (
        result.state === "failed_before_submit" ||
        result.state === "not_authenticated"
      ) {
        // Nothing was sent, so a refusal may say that the settings moved.
        if (!separateAttempt && marked) {
          // Go withdraws the mark of exactly this attempt. The answer decides
          // what the owner is told, so it is waited for like any change.
          const { answer: cleared } = await configuration()!.custody("clear", {
            scope: connectorAppScope(binding),
            separate: false,
          });
          if (cleared.status !== "done")
            return configurationFailure(
              cleared.status === "refused" &&
                cleared.code === "CONNECTOR_APP_VERIFICATION_STATE_CHANGED"
                ? "CONNECTOR_APP_VERIFICATION_STATE_CHANGED"
                : "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
            );
        } else if (await soon(settingsMoved(binding)))
          // No mark, or one that is an earlier check's and stays.
          return configurationFailure(
            "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
          );
        const preSubmitCode = result.code;
        return configurationFailure(
          preSubmitCode === "CHATGPT_TEMPORARY_CHAT_REQUIRED" ||
            preSubmitCode === "CHATGPT_INSTANT_MODEL_REQUIRED"
            ? preSubmitCode
            : (pageRefusal(preSubmitCode ?? null) ??
                "CONNECTOR_APP_VERIFICATION_BEFORE_SUBMIT_FAILED"),
        );
      }
      if (!claimed) {
        return configurationFailure(
          result.state === "outcome_unknown"
            ? "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN"
            : "CONNECTOR_APP_VERIFICATION_STATE_UNAVAILABLE",
        );
      }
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
    // refusal is said any more, only a recorded proof or an unknown outcome.
    type ReceiptProbe = Readonly<
      | { state: "changed" }
      | {
          state: "receipt";
          challengeSha256: string;
          workspaceId: string | null;
        }
    >;
    const own = (
      proof: { challengeSha256: string },
      workspace: string | null,
    ) =>
      proof.challengeSha256 === expectedBinding.challengeSha256 &&
      workspace === expectedBinding.workspaceId;
    // Go is asked beside the polls and never delays one: at the first without
    // this receipt, and after a few more, one question at a time.
    let polls = 0;
    let asking = false;
    let moved = false;
    let observed: ReceiptProbe | null = null;
    try {
      observed = await waitForConnectorAppReceipt<ReceiptProbe>(
        async () => {
          if (moved || desktopGoCore() !== verificationCore)
            return { state: "changed" };
          const state =
            await verificationCore.observeComputerConnectorVerification();
          const proof = connectorVerificationProof(state);
          if (
            !(proof && own(proof.receipt, proof.workspaceId)) &&
            !asking &&
            polls++ % questionPolls === 0
          ) {
            asking = true;
            void settingsMoved(expectedBinding).then((answer) => {
              moved = answer;
              asking = false;
            });
          }
          if (!proof) return null;
          return {
            state: "receipt",
            challengeSha256: proof.receipt.challengeSha256,
            workspaceId: proof.workspaceId,
          };
        },
        (probe) => probe.state === "changed" || own(probe, probe.workspaceId),
      );
    } catch {
      // A wait that cannot be read saw no receipt.
    }
    if (observed?.state === "changed")
      return configurationFailure("CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN");
    // Go judges the settings and the proof together, also where no receipt was
    // seen. A record that may have been written keeps its own unknown code.
    const recorded = await connectorCheck().checkSecureMcpAttachment(
      expectedBinding.workspaceId,
      expectedBinding,
    );
    if (recorded.ok) return recorded;
    return configurationFailure(
      unrecordedEffect(
        recorded.error,
        "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
      ),
    );
  }
  return { verifySecureMcpApp };
}
