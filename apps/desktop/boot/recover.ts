import type { ChatGptTaskJournalResult } from "../../../src/apps/desktop/chatgpt/record";
import { runDesktopStartupBoundary } from "../host/reason";
import type { ProductConfigurationService } from "../configuration/product";
import type { OperationLedger } from "../chat/ledger";
import type { RetainedConversation } from "../chat/retained";
import {
  publishDeepTests,
  recoverChatGptTask,
  recoverDeepTests,
  recoveredOperations,
} from "../chat/recover";
import { startupRouteOptions } from "../chat/route";
import { startCodexRecheck } from "../host/recheck";
import { recordedCodexProbe } from "../operations/codex";
import { probeCodexHost } from "../provider/probe";
import { startEngineContext, startModelRoute } from "../task/launch";
import type { DesktopBase } from "./base";
import type { DesktopSteps } from "./steps";
import type { Admission } from "./steps";

// What the previous run left is read back before the retained ChatGPT route
// opens, and the task and context owners start over it. What an engine needs
// is apart from what an app run does once: a later engine of the same run is
// given the first without the second.

/**
 * The two reads a first engine and a later one ask differently: a later one has
 * to end first what the run holds of the one before it.
 */
export type EngineReads = Readonly<{
  ledger: Pick<OperationLedger, "recover">;
  conversation: Pick<RetainedConversation, "recover">;
}>;

/**
 * Once for an engine: Go's records are read back. Answers the address of the
 * retained conversation. `current` throws once a later engine was given up on,
 * before anything is asked of the one after it or published over its answers.
 */
export async function recoverEngineRecords(
  base: DesktopBase,
  done: DesktopSteps,
  reads: EngineReads,
  admission: Admission,
  configuration: ProductConfigurationService,
  proceed: () => void,
  current: () => void = () => undefined,
): Promise<string | null> {
  const { cells } = base;
  const { freshStartup } = admission;
  // Go records whether a connector key is saved, before any start or resume. A
  // key file it cannot read records nothing and does not stop the launch.
  await configuration.custody("settle", {});
  proceed();
  current();
  await recoverChatGptTask({
    recover: async () =>
      (await recoveredOperations(reads.ledger, false, freshStartup))[0] ?? null,
    recordObservation: (result: ChatGptTaskJournalResult) =>
      configuration.recordChatGptObservation(
        done.chatGptJournalObservation(result),
      ),
    setRecoverableTask: (task) => {
      current();
      cells.recovery.task.set(task);
    },
    setObservationPersisted: (persisted) => {
      current();
      cells.recovery.observationPersisted.set(persisted);
    },
  });
  proceed();
  current();
  const deepTests = await recoverDeepTests(() =>
    recoveredOperations(reads.ledger, true, freshStartup),
  );
  current();
  publishDeepTests(deepTests, {
    setTests: cells.recovery.deepTests.set,
    setReady: cells.recovery.deepTestsReady.set,
  });
  proceed();
  // Go removes the attachment copies that an earlier run left.
  await done.preparedTasks.recover();
  proceed();
  current();
  // Go reads the retained conversation: the route opens it, or home.
  const retainedUrl = await reads.conversation.recover(
    cells.chat.e2eOrigin.get(),
  );
  proceed();
  return retainedUrl;
}

/** Once for an engine: the context owner starts over it and settles the last. */
export async function recoverEngineContext(
  done: DesktopSteps,
  proceed: () => void,
  moved?: () => void,
): Promise<void> {
  await startEngineContext(done, process.env, proceed, moved);
}

// Once for an app run: the managed ChatGPT route, which keeps its page when the
// engine is gone.
function openChatRoute(
  base: DesktopBase,
  done: DesktopSteps,
  retainedUrl: string | null,
): void {
  const { cells } = base;
  const { runtimeEnvironment } = base.environment;
  const chatGptUrl = cells.chat.homeUrl.get();
  const e2eChatGptOrigin = cells.chat.e2eOrigin.get();
  const chatGptInitialUrl = retainedUrl ?? chatGptUrl;
  cells.chat.route.set(
    done.createManagedChatGptRoute(
      startupRouteOptions({
        homeUrl: chatGptUrl,
        initialUrl: chatGptInitialUrl,
        e2eOrigin: e2eChatGptOrigin,
        e2eLane: process.env.FAROL_E2E === "1",
        environment: runtimeEnvironment,
        window: cells.view.window.get,
        presentation: done.chatGptWindowPresentationOption,
        embedded: base.embeddedBrowserEnabled,
        signInSurfaceFactory: done.signInChatGptSurfaceFactory,
        signInOutcome: cells.signIn.outcome,
        openGeneration: cells.signIn.openGeneration,
        recordSignInOutcome: done.recordChatGptSignInOutcome,
        blocked: done.chatGptSignInBlocked,
        applyLayout: done.applyLayout,
        notice: base.pageNotice,
        writeError: (line) => console.error(line),
      }),
    ),
  );
}

export async function recoverChat(
  base: DesktopBase,
  done: DesktopSteps,
  admission: Admission,
  configuration: ProductConfigurationService,
  proceed: () => void,
): Promise<void> {
  const retainedUrl = await recoverEngineRecords(
    base,
    done,
    {
      ledger: done.operationLedger,
      conversation: done.retainedConversation,
    },
    admission,
    configuration,
    proceed,
  );
  openChatRoute(base, done, retainedUrl);
  await runDesktopStartupBoundary("task-state", async () => {
    // For each engine.
    await done.initializeLiveTaskState();
    proceed();
    // Once for the run: the expiry timer of a product agent.
    await done.recoverProductAgentExpiry();
  });
  proceed();
  await runDesktopStartupBoundary("context", async () => {
    await recoverEngineContext(done, proceed);
    // Once for the run: running Codex hosts hold what these two serve.
    await startModelRoute(done, process.env, proceed);
  });
}

/** Once for an engine: it holds the proofs of the chosen Codex in memory only. */
export function recheckCodex(base: DesktopBase, done: DesktopSteps): void {
  const { cells } = base;
  const { buildIdentity, statePaths } = base.environment;
  startCodexRecheck(
    {
      documents: () => cells.desk.goCore.get()?.documents,
      admission: done.desktopAdmission,
      probe: recordedCodexProbe(done.operationsStore, probeCodexHost),
      scratchRoot: () => statePaths().codexHostProbe,
      buildId: buildIdentity.buildId,
    },
    cells.work.hostCheckClients,
  );
}
