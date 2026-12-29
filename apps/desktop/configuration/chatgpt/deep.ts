import type { CheckPage } from "../../bridge/chat/operation";
import { CheckInterruption } from "../../chatgpt/turn/run";
import {
  ProductConfigurationResultSchema,
  type ProductConfigurationResult,
} from "../../ipc/configuration/contract";
import type { OperationLedger } from "../../chat/task/ledger";
import type { ChatGptRoute } from "../../chatgpt/route";
import {
  ChatGptTaskJournalOperationIdSchema,
  type ChatGptTaskJournalRecord,
} from "../../chatgpt/record";
import { connectionCause } from "../../connector/connection";
import type { selectedConnectorApp } from "../../ipc/configuration/selected";
import type { ProductConfigurationService } from "../product";
import type { SecureMcpConnectorRuntime } from "../../connector/remote";
import type { DesktopGoCore } from "../../core/host";
import type { DesktopAdmission } from "../../host/admission";
import type { DesktopAuthority } from "../../host/computer/authority";
import { authorityFailure } from "../computer/authority";

type DeepRoute = Pick<
  ChatGptRoute,
  "captureManualTaskTarget" | "runReadonlyTask"
>;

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
  recoverableChatGptTask: () => object | null;
  connectorStartInFlight: () => Promise<void> | null;
  directChatStart: () => object | null;
  goReadonlyConversation: () => object | null;
  desktopAdmission: Pick<
    DesktopAdmission,
    "closed" | "occupied" | "reserveAdmitted"
  >;
  authority: Pick<DesktopAuthority, "hold">;
  operationLedger: Pick<
    OperationLedger,
    "begin" | "permit" | "finish" | "acknowledge" | "operation"
  >;
  configurationFailure: (
    code: Extract<ProductConfigurationResult, { ok: false }>["error"],
  ) => ProductConfigurationResult;
  currentSurfaceLayout: () => Readonly<{ pageVisible: boolean }> | null;
  selectedConnectorApp: typeof selectedConnectorApp;
}>;

// The cause that a refusal of Go names to the owner, or null for any other.
const goCause = (code: string) =>
  code === "CONNECTOR_APP_VERIFICATION_STATE_CHANGED"
    ? code
    : connectionCause(code);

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
    recoverableChatGptTask,
    connectorStartInFlight,
    directChatStart,
    goReadonlyConversation,
    desktopAdmission,
    operationLedger,
    configurationFailure,
    currentSurfaceLayout,
    selectedConnectorApp,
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
    type Code = Extract<ProductConfigurationResult, { ok: false }>["error"];
    const log = (code: string) =>
      console.error(
        `FAROL_DEEP_TEST_REFUSED ${code} chatgpt=${desktopAdmission.occupied("chatgpt-task")} connector=${desktopAdmission.occupied("connector-task")} running=${connector?.isRunning() ?? false} page=${currentSurfaceLayout()?.pageVisible === true} section=${section()} overlay=${shellOverlay()} home=${browserHomeSurfaceOpen()} task=${routeTaskId}`,
      );
    const refuse = (code: Code): ProductConfigurationResult => {
      log(code);
      return configurationFailure(code);
    };
    if (
      desktopAdmission.closed() ||
      desktopAdmission.occupied("chatgpt-task") ||
      desktopAdmission.occupied("connector-task") ||
      pendingChatGptReadonlyTask() !== null ||
      conversationRunning() ||
      connectorStartInFlight() !== null
    )
      return refuse("CHATGPT_TASK_IN_PROGRESS");
    if (
      !owner ||
      !core ||
      !core.backendAvailable ||
      snapshot?.status !== "ready"
    )
      return refuse("SETTINGS_UNAVAILABLE");
    if (!deepTestRecoveryReady()) return refuse("CHATGPT_TASK_JOURNAL_FAILED");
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
    const shown = selectedConnectorApp(snapshot.settings.connectors.secureMcp);
    const pageCurrent = () =>
      configuration() === owner &&
      desktopGoCore() === core &&
      core.backendAvailable &&
      targetCurrent() &&
      !desktopAdmission.closed() &&
      selectedTaskId() === routeTaskId &&
      (routeTaskId === ""
        ? chatGptRoute() === route && browserHomeSurfaceOpen()
        : liveTaskRoutes.get(routeTaskId) === route) &&
      section() === "browser" &&
      shellOverlay() === "none" &&
      currentSurfaceLayout()?.pageVisible === true;
    // Go judges the connection at the begin and once more at the permit. This is
    // the look that no call can take: the same session, still running, directly
    // before the click. A client that exited runs on until a Stop settles it.
    const isCurrent = () =>
      pageCurrent() &&
      binding != null &&
      core.currentComputerConnectorBinding() === binding &&
      connector !== null &&
      secureMcpConnectorRuntime() === connector &&
      connector.isRunning() &&
      connector.getTunnelObservation() === null &&
      !connector.hasUnresolvedEffect();
    const chatAdmission = desktopAdmission.reserveAdmitted("chatgpt-task");
    const connectorAdmission = desktopAdmission.reserveAdmitted(
      "connector-task",
      "manual-diagnostic",
    );
    let covered: Awaited<ReturnType<typeof authority.hold>> | null = null;
    let prepared = false;
    const intent: { status: "waiting" | "requested" | "granted" | "refused" } =
      { status: "waiting" };
    let phase: CheckPage["phase"] = "not_attempted";
    try {
      const refused = await chatAdmission.refusal();
      if (refused) return configurationFailure(refused);
      covered = await authority.hold("check");
      if (!covered.held) return configurationFailure(authorityFailure(covered));
      // Nothing is stored yet, so a change seen here is only a refusal.
      if (!pageCurrent())
        return refuse("CONNECTOR_APP_VERIFICATION_STATE_CHANGED");
      const begun = await operationLedger.begin(operationId, test, {
        appName: shown,
        unread: recoverableChatGptTask() !== null,
      });
      // An unknown answer may have stored the attempt: it is not a refusal.
      prepared = begun.status !== "refused";
      if (begun.status === "refused") {
        if (begun.code === "CHATGPT_TASK_RESULT_UNREAD")
          return refuse(begun.code);
        const cause = goCause(begun.code);
        if (cause) return refuse(cause);
      }
      if (begun.status !== "done") throw new Error("DEEP_TEST_UNAVAILABLE");
      const { prompt, appName } = begun.value;
      // The page or the session may have changed while the attempt was stored,
      // or the desktop may not have seen the session yet. Then the
      // route is not touched, and the attempt is kept as one that sent nothing.
      const run = () =>
        route.runReadonlyTask(
          prompt,
          [],
          {
            manualDeepTest: true,
            manualSubmissionOnly: true,
            onCheckPhase: (step) => {
              phase = step;
            },
            beforeSend: isCurrent,
            onDispatchIntent: async () => {
              if (!isCurrent()) throw new Error("DEEP_TEST_CHANGED");
              if (intent.status !== "granted") {
                if (intent.status !== "waiting")
                  throw new Error("DEEP_TEST_UNAVAILABLE");
                intent.status = "requested";
                const permit = await operationLedger.permit(operationId);
                if (permit.status !== "done") {
                  if (permit.status === "refused") intent.status = "refused";
                  throw new Error("DEEP_TEST_UNAVAILABLE");
                }
                intent.status = "granted";
              }
              if (!isCurrent()) throw new Error("DEEP_TEST_CHANGED");
            },
          },
          "ordinary",
          { name: appName },
        );
      const observe = async (): Promise<CheckPage> => {
        if (!isCurrent())
          return {
            phase,
            event: "session",
            notDispatched: false,
            deltaCount: 0,
            observedCharacters: 0,
          };
        try {
          const page = await run();
          return {
            phase,
            event: page.code ?? "click",
            notDispatched: false,
            deltaCount: page.deltaCount,
            observedCharacters: page.observedCharacters,
          };
        } catch (error) {
          if (!(error instanceof CheckInterruption)) throw error;
          const { phase: step, documentChanged, notDispatched } = error.facts;
          return {
            phase: step,
            event: documentChanged ? "document" : "throw",
            notDispatched,
            deltaCount: 0,
            observedCharacters: 0,
          };
        }
      };
      const facts = await observe();
      // Nothing is recorded over an intent that may be stored: the next start
      // reads it back.
      if (intent.status === "requested")
        throw new Error("DEEP_TEST_UNAVAILABLE");
      const retained = await operationLedger.finish(operationId, {
        ...facts,
        intentRefused: intent.status === "refused",
      });
      if (retained.status !== "done")
        throw new Error("DEEP_TEST_RESULT_MISSING");
      const { record, cause } = retained.value;
      if (!record.result) throw new Error("DEEP_TEST_RESULT_MISSING");
      if (cause) log(cause);
      setRecoverableDeepTests([...recoverableDeepTests(), record]);
      return ProductConfigurationResultSchema.parse({
        ok: true,
        snapshot: owner.snapshot(),
        evidence: {
          kind: "chatgpt.deep-test-result",
          operationId,
          state: record.result.state,
          code: cause ?? record.result.code,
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
