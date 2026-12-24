import { randomUUID } from "node:crypto";
import {
  ProductConfigurationResultSchema,
  type ProductConfigurationResult,
  type ProductSettings,
} from "../../../src/pkg/product-settings/contract";
import type { OperationLedger } from "../chat/ledger";
import type { ChatGptRoute } from "../../../src/apps/desktop/chatgpt/route";
import {
  ChatGptTaskJournalOperationIdSchema,
  type ChatGptTaskJournalRecord,
} from "../../../src/apps/desktop/chatgpt/record";
import { connectionCheckRuntimeRefusal } from "../connector/connection";
import type { connectorRuntimeUncertain } from "../../../src/pkg/product-settings/uncertainty";
import type { connectorWorkspaceSelection } from "../../../src/pkg/product-settings/choice";
import type { selectedConnectorApp } from "../../../src/pkg/product-settings/connector-app-selection";
import type { currentConnectorAttachment } from "../connector/wait";
import type { ProductConfigurationService } from "./product";
import type { SecureMcpConnectorRuntime } from "../connector/remote";
import type {
  computerConnectorAdmission,
  SummaryFenceRecovery,
} from "../recovery/fence";
import type { DesktopGoCore } from "../core/host";
import type { DesktopAdmission } from "../host/admission";
import type { DesktopAuthority } from "../host/authority";
import { authorityFailure } from "./authority";

type DeepRoute = Pick<
  ChatGptRoute,
  "captureManualTaskTarget" | "runReadonlyTask"
>;

// The binding the check proves its attachment against. Main's own helper
// (`connectorAppBindingCurrent`) declares the same closed shape.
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

// Main owns the mutable state and the helper definitions. Everything here is a
// late getter, setter or callback, bound to its real receiver at call time; the
// module copies no state and constructs no owner of its own. `selectedTaskId`,
// `section` and `shellOverlay` are read afresh on every use, including each
// iteration of the layout wait, so a change made while a check waits is seen.
// `liveTaskRoutes` and `operationLedger` are `const` in main and are shared by
// reference.
export type ConfigurationDeepPorts = Readonly<{
  configuration: () => ProductConfigurationService | null;
  desktopGoCore: () => Pick<
    DesktopGoCore,
    "backendAvailable" | "currentComputerConnectorBinding"
  > | null;
  secureMcpConnectorRuntime: () => Pick<
    SecureMcpConnectorRuntime,
    "isRunning" | "getTunnelObservation" | "hasUnresolvedEffect"
  > | null;
  chatGptRoute: () => DeepRoute | null;
  liveTaskRoutes: ReadonlyMap<string, DeepRoute>;
  selectedTaskId: () => string;
  section: () => string;
  shellOverlay: () => string;
  browserHomeSurfaceOpen: () => boolean;
  setBrowserHomeSurfaceOpen: (value: boolean) => void;
  deepTestRecoveryReady: () => boolean;
  setDeepTestRecoveryReady: (value: boolean) => void;
  recoverableDeepTests: () => readonly ChatGptTaskJournalRecord[];
  setRecoverableDeepTests: (value: readonly ChatGptTaskJournalRecord[]) => void;
  pendingChatGptReadonlyTask: () => object | null;
  pendingChatGptAttachmentTask: () => object | null;
  recoverableChatGptTask: () => object | null;
  connectorStartInFlight: () => Promise<void> | null;
  directChatStart: () => object | null;
  goReadonlyConversation: () => object | null;
  summaryFenceRecovery: () => SummaryFenceRecovery | null;
  desktopAdmission: Pick<
    DesktopAdmission,
    "closed" | "occupied" | "reserveAdmitted"
  >;
  authority: Pick<DesktopAuthority, "hold">;
  operationLedger: Pick<
    OperationLedger,
    "begin" | "permit" | "finish" | "acknowledge" | "operation"
  >;
  buildIdentity: Readonly<{ buildId: string }>;
  configurationFailure: (
    code: Extract<ProductConfigurationResult, { ok: false }>["error"],
  ) => ProductConfigurationResult;
  currentSurfaceLayout: () => Readonly<{ pageVisible: boolean }> | null;
  connectorRuntimeUncertain: typeof connectorRuntimeUncertain;
  computerConnectorAdmission: typeof computerConnectorAdmission;
  currentConnectorAttachment: typeof currentConnectorAttachment;
  selectedConnectorApp: typeof selectedConnectorApp;
  connectorWorkspaceSelection: typeof connectorWorkspaceSelection;
  connectorAppBindingCurrent: (
    settings: ProductSettings,
    expected: ConnectorAppVerificationBinding,
    workspaceOf?: (settings: ProductSettings) => string | null | undefined,
  ) => boolean;
}>;

export function createConfigurationDeep(ports: ConfigurationDeepPorts) {
  const {
    authority,
    configuration,
    desktopGoCore,
    secureMcpConnectorRuntime,
    chatGptRoute,
    liveTaskRoutes,
    selectedTaskId,
    section,
    shellOverlay,
    browserHomeSurfaceOpen,
    setBrowserHomeSurfaceOpen,
    deepTestRecoveryReady,
    setDeepTestRecoveryReady,
    recoverableDeepTests,
    setRecoverableDeepTests,
    pendingChatGptReadonlyTask,
    pendingChatGptAttachmentTask,
    recoverableChatGptTask,
    connectorStartInFlight,
    directChatStart,
    goReadonlyConversation,
    summaryFenceRecovery,
    desktopAdmission,
    operationLedger,
    buildIdentity,
    configurationFailure,
    currentSurfaceLayout,
    connectorRuntimeUncertain,
    computerConnectorAdmission,
    currentConnectorAttachment,
    selectedConnectorApp,
    connectorWorkspaceSelection,
    connectorAppBindingCurrent,
  } = ports;

  // The check types into the page on screen and reads no reply, so what is
  // saved of a conversation does not refuse it; a conversation under way does.
  const conversationRunning = () =>
    directChatStart() !== null || goReadonlyConversation() !== null;

  async function runManualDeepTest(
    operationId: string,
    expectedTaskId: string,
    test: "connection" | "deep" = "deep",
  ): Promise<ProductConfigurationResult> {
    if (!ChatGptTaskJournalOperationIdSchema.safeParse(operationId).success)
      return configurationFailure("SETTINGS_INPUT_INVALID");
    const owner = configuration();
    const core = desktopGoCore();
    const connector = secureMcpConnectorRuntime();
    const snapshot = owner?.snapshot();
    const originalRoute =
      expectedTaskId === ""
        ? chatGptRoute()
        : liveTaskRoutes.get(expectedTaskId);
    const targetCurrent = originalRoute?.captureManualTaskTarget();
    // The ChatGPT home document can already be on screen without the open-browser
    // flag. Treat that loaded page as the home surface instead of reporting a
    // phantom in-progress task.
    if (expectedTaskId === "" && targetCurrent) setBrowserHomeSurfaceOpen(true);
    if (selectedTaskId() !== expectedTaskId || !originalRoute || !targetCurrent)
      return configurationFailure("CHATGPT_ROUTE_UNAVAILABLE");
    const deadline = performance.now() + 1500;
    while (
      shellOverlay() === "task-menu" &&
      selectedTaskId() === expectedTaskId &&
      section() === "browser" &&
      !desktopAdmission.closed() &&
      performance.now() < deadline
    ) {
      await new Promise((resolve) => setTimeout(resolve, 20));
    }
    const routeTaskId = selectedTaskId();
    const route =
      routeTaskId === "" ? chatGptRoute() : liveTaskRoutes.get(routeTaskId);
    const binding = core?.currentComputerConnectorBinding();
    // Each cause answers as itself, so that the owner is told the one thing to
    // do about it. Other work comes first: it ends by itself.
    const refuse = (
      code: Extract<ProductConfigurationResult, { ok: false }>["error"],
    ): ProductConfigurationResult => {
      console.error(
        `FAROL_DEEP_TEST_REFUSED ${code} chatgpt=${desktopAdmission.occupied("chatgpt-task")} connector=${desktopAdmission.occupied("connector-task")} running=${connector?.isRunning() ?? false} page=${currentSurfaceLayout()?.pageVisible === true} section=${section()} overlay=${shellOverlay()} home=${browserHomeSurfaceOpen()} task=${routeTaskId}`,
      );
      return configurationFailure(code);
    };
    if (
      desktopAdmission.closed() ||
      desktopAdmission.occupied("chatgpt-task") ||
      desktopAdmission.occupied("connector-task") ||
      pendingChatGptReadonlyTask() !== null ||
      pendingChatGptAttachmentTask() !== null ||
      conversationRunning() ||
      connectorStartInFlight() !== null
    )
      return refuse("CHATGPT_TASK_IN_PROGRESS");
    // It does not end by itself: the owner clears it from the refusal.
    if (recoverableChatGptTask() !== null)
      return refuse("CHATGPT_TASK_RESULT_UNREAD");
    if (
      !owner ||
      !core ||
      !core.backendAvailable ||
      snapshot?.status !== "ready"
    )
      return refuse("SETTINGS_UNAVAILABLE");
    if (!deepTestRecoveryReady()) return refuse("CHATGPT_TASK_JOURNAL_FAILED");
    const settings = snapshot.settings;
    const live = settings.connectors.secureMcp.runtime;
    // The same ordered causes as Ping, plus what only a Full check waits for.
    const cause = connectionCheckRuntimeRefusal({
      appSelected: selectedConnectorApp(settings.connectors.secureMcp) !== null,
      workspaceKnown: true,
      tunnelPresent: settings.connectors.secureMcp.tunnelId !== null,
      runtimeState: live?.state ?? "missing",
      // Without a binding nothing runs; it is not a connection never set up.
      buildCurrent: !binding || binding.buildId === buildIdentity.buildId,
      generationsCurrent:
        !binding ||
        binding.connectorGeneration ===
          String(settings.connectors.secureMcp.generation),
      running:
        Boolean(binding) &&
        connector?.isRunning() === true &&
        connector.getTunnelObservation() === null,
      unresolvedEffect:
        connector?.hasUnresolvedEffect() === true ||
        connector?.getTunnelObservation()?.state === "outcome_unknown" ||
        connectorRuntimeUncertain(settings) ||
        settings.connectors.secureMcp.appVerificationPending === true ||
        settings.setup.chatgpt.outcomeUnknown ||
        settings.setup.computer.outcomeUnknown ||
        Boolean(settings.computer.pendingEdit) ||
        !computerConnectorAdmission(summaryFenceRecovery()).admissible,
    });
    if (cause) return refuse(cause);
    if (
      routeTaskId !== expectedTaskId ||
      !route ||
      route !== originalRoute ||
      !targetCurrent() ||
      !currentSurfaceLayout()?.pageVisible ||
      section() !== "browser" ||
      shellOverlay() !== "none" ||
      (routeTaskId === "" && !browserHomeSurfaceOpen())
    )
      return refuse("CHATGPT_ROUTE_UNAVAILABLE");
    const selected = settings.connectors.secureMcp;
    const attachment = currentConnectorAttachment(
      settings,
      buildIdentity.buildId,
    );
    const appName = selectedConnectorApp(selected);
    const runtime = selected.runtime;
    // Full check must send when the tunnel/runtime are live. A consumed
    // attachment is preferred; otherwise use (or mint) the same one-time
    // challenge Ping already uses. Missing attachment alone is not "not ready".
    let challenge = selected.challenge;
    const challengeCurrent =
      challenge != null &&
      runtime?.state === "ready" &&
      challenge.buildId === runtime.buildId &&
      challenge.runtimeGeneration === runtime.runtimeGeneration &&
      challenge.computerGeneration === runtime.computerGeneration;
    // The causes above have named each of these; the types still ask.
    if (!appName || !selected.tunnelId || !runtime || !connector || !binding)
      return refuse("CONNECTOR_APP_VERIFICATION_NOT_READY");
    if (!attachment && !challengeCurrent) {
      const issued = await owner.recordSecureMcpChallenge({
        challenge: randomUUID(),
        runtimeGeneration: runtime.runtimeGeneration,
        computerGeneration: runtime.computerGeneration,
        buildId: runtime.buildId,
      });
      if (!issued.ok || issued.snapshot.status !== "ready")
        return configurationFailure("CONNECTOR_APP_VERIFICATION_NOT_READY");
      challenge = issued.snapshot.settings.connectors.secureMcp.challenge;
      if (
        !challenge ||
        challenge.buildId !== runtime.buildId ||
        challenge.runtimeGeneration !== runtime.runtimeGeneration ||
        challenge.computerGeneration !== runtime.computerGeneration
      )
        return configurationFailure("CONNECTOR_APP_VERIFICATION_NOT_READY");
    }
    // Folders may be saved with none checked now. The currency check below
    // chooses the same way, or it would call every such check changed.
    const workspaceOf = (current: typeof settings) => {
      const chosen =
        attachment?.workspaceId ?? connectorWorkspaceSelection(current);
      if (chosen !== undefined) return chosen;
      const verifiedId = current.setup.computer.verified?.workspaceId;
      return verifiedId &&
        current.computer.workspaces.some(
          (item) => item.workspaceId === verifiedId,
        )
        ? verifiedId
        : (current.computer.workspaces[0]?.workspaceId ?? null);
    };
    const workspaceId = workspaceOf(settings);
    const challengeSha256 =
      attachment?.challengeSha256 ?? challenge?.challengeSha256;
    if (!challengeSha256)
      return configurationFailure("CONNECTOR_APP_VERIFICATION_NOT_READY");
    const expected: ConnectorAppVerificationBinding = {
      tunnelId: selected.tunnelId,
      connectorGeneration: selected.generation,
      computerGeneration: settings.computer.generation,
      runtimeGeneration: runtime.runtimeGeneration,
      challengeSha256,
      buildId: buildIdentity.buildId,
      workspaceId,
      appName,
    };
    const isCurrent = () => {
      const latest = owner.snapshot();
      // connectorAppBindingCurrent already accepts live challenge or attachment.
      return (
        configuration() === owner &&
        desktopGoCore() === core &&
        core.backendAvailable &&
        secureMcpConnectorRuntime() === connector &&
        connector.isRunning() &&
        connector.getTunnelObservation() === null &&
        targetCurrent() &&
        !connector.hasUnresolvedEffect() &&
        core.currentComputerConnectorBinding() === binding &&
        !desktopAdmission.closed() &&
        selectedTaskId() === routeTaskId &&
        (routeTaskId === ""
          ? chatGptRoute() === route && browserHomeSurfaceOpen()
          : liveTaskRoutes.get(routeTaskId) === route) &&
        section() === "browser" &&
        shellOverlay() === "none" &&
        currentSurfaceLayout()?.pageVisible === true &&
        latest.status === "ready" &&
        !latest.settings.computer.pendingEdit &&
        !latest.settings.setup.computer.outcomeUnknown &&
        !connectorRuntimeUncertain(latest.settings) &&
        computerConnectorAdmission(summaryFenceRecovery()).admissible &&
        !latest.settings.setup.chatgpt.outcomeUnknown &&
        latest.settings.connectors.secureMcp.appVerificationPending !== true &&
        connectorAppBindingCurrent(latest.settings, expected, workspaceOf)
      );
    };
    // The challenge above may have been awaited: ask for the lanes and for a
    // conversation again.
    if (
      desktopAdmission.occupied("chatgpt-task") ||
      desktopAdmission.occupied("connector-task") ||
      conversationRunning()
    )
      return configurationFailure("CHATGPT_TASK_IN_PROGRESS");
    const chatAdmission = desktopAdmission.reserveAdmitted("chatgpt-task");
    const connectorAdmission = desktopAdmission.reserveAdmitted(
      "connector-task",
      "manual-diagnostic",
    );
    let covered: Awaited<ReturnType<typeof authority.hold>> | null = null;
    let prepared = false;
    let intent = false;
    let unproven = false;
    try {
      const refused = await chatAdmission.refusal();
      if (refused) return configurationFailure(refused);
      covered = await authority.hold("check");
      if (!covered.held) return configurationFailure(authorityFailure(covered));
      // Nothing is stored yet, so a change seen here is only a refusal.
      if (!isCurrent())
        return refuse("CONNECTOR_APP_VERIFICATION_STATE_CHANGED");
      const begun = await operationLedger.begin(operationId, test, appName);
      // An unknown answer may have stored the attempt: it is not a refusal.
      prepared = begun.status !== "refused";
      if (begun.status !== "done") throw new Error("DEEP_TEST_UNAVAILABLE");
      const { prompt } = begun.value;
      // The target may have changed while the attempt was stored. Then the
      // route is not touched, and the attempt is kept as one that sent nothing.
      const run = () =>
        route.runReadonlyTask(
          prompt,
          [],
          {
            manualDeepTest: true,
            manualSubmissionOnly: true,
            beforeSend: isCurrent,
            onDispatchIntent: async () => {
              if (!isCurrent()) throw new Error("DEEP_TEST_CHANGED");
              if (!intent) {
                const permit = await operationLedger.permit(operationId);
                if (permit.status !== "done") {
                  unproven ||= permit.status === "unknown";
                  throw new Error("DEEP_TEST_UNAVAILABLE");
                }
                intent = true;
              }
              if (!isCurrent()) throw new Error("DEEP_TEST_CHANGED");
            },
          },
          "ordinary",
          { name: appName },
        );
      const result = isCurrent()
        ? await run()
        : ({
            state: "failed_before_submit",
            code: "CHATGPT_SUBMIT_UNAVAILABLE",
            deltaCount: 0,
            observedCharacters: 0,
          } as const);
      // Nothing is recorded over an intent that may be stored: the next start
      // reads it back.
      if (unproven) throw new Error("DEEP_TEST_UNAVAILABLE");
      const retained = await operationLedger.finish(operationId, {
        state: result.state,
        code: result.code,
        deltaCount: result.deltaCount,
        observedCharacters: result.observedCharacters,
      });
      if (retained.status !== "done")
        throw new Error("DEEP_TEST_RESULT_MISSING");
      setRecoverableDeepTests([...recoverableDeepTests(), retained.value]);
      return ProductConfigurationResultSchema.parse({
        ok: true,
        snapshot: owner.snapshot(),
        evidence: {
          kind: "chatgpt.deep-test-result",
          operationId,
          state: result.state,
          code: result.code,
        },
      });
    } catch {
      if (prepared) setDeepTestRecoveryReady(false);
      return configurationFailure(
        prepared
          ? "CHATGPT_CONVERSATION_UNCONFIRMED"
          : "CHATGPT_TASK_JOURNAL_FAILED",
      );
    } finally {
      chatAdmission.release();
      connectorAdmission.release();
      if (covered?.held) void covered.release();
    }
  }

  function deepTestStatus(): ProductConfigurationResult {
    const owner = configuration();
    if (!owner || !deepTestRecoveryReady())
      return configurationFailure("CHATGPT_TASK_JOURNAL_FAILED");
    return ProductConfigurationResultSchema.parse({
      ok: true,
      snapshot: owner.snapshot(),
      evidence: {
        kind: "chatgpt.deep-test-status",
        attempts: recoverableDeepTests()
          .filter(
            (record) =>
              record.phase === "result_retained" && record.result !== null,
          )
          .map((record) => ({
            operationId: record.operationId,
            state: record.result!.state,
            code: record.result!.code,
          })),
      },
    });
  }

  async function acknowledgeDeepTest(
    operationId: string,
  ): Promise<ProductConfigurationResult> {
    if (
      desktopAdmission.occupied("chatgpt-task") ||
      desktopAdmission.occupied("connector-task") ||
      !deepTestRecoveryReady()
    )
      return configurationFailure("CHATGPT_TASK_IN_PROGRESS");
    const record = recoverableDeepTests().find(
      (item) =>
        item.operationId === operationId &&
        item.phase === "result_retained" &&
        item.result !== null,
    );
    if (!record) return configurationFailure("CHATGPT_TASK_RESULT_NOT_FOUND");
    const acknowledged = await operationLedger.acknowledge(
      record.operationId,
      record.operationId,
    );
    if (acknowledged.status !== "done") {
      setDeepTestRecoveryReady(false);
      return configurationFailure("CHATGPT_CONVERSATION_UNCONFIRMED");
    }
    setRecoverableDeepTests(
      recoverableDeepTests().filter((item) => item !== record),
    );
    return deepTestStatus();
  }

  // Quit waits for an admitted attempt to its last write.
  const admitted = (run: () => Promise<ProductConfigurationResult>) =>
    operationLedger.operation(run, () =>
      configurationFailure("CHATGPT_TASK_JOURNAL_FAILED"),
    );

  return Object.freeze({
    runManualDeepTest: (...args: Parameters<typeof runManualDeepTest>) =>
      admitted(() => runManualDeepTest(...args)),
    deepTestStatus,
    acknowledgeDeepTest: (operationId: string) =>
      admitted(() => acknowledgeDeepTest(operationId)),
  });
}
