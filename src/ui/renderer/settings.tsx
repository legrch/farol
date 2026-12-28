import { UnresolvedActionsContent } from "../../../apps/desktop/renderer/unresolved";
import { setupStepCheck } from "./setup-gate";
import { connectionPresentation } from "../../../apps/desktop/renderer/computer/connection/model";
import { connectionWords } from "../../../apps/desktop/renderer/tone";
import { useEffect, useRef, useState } from "react";
import {
  ProductConfigurationCommandSchema,
  type ProductSettings,
} from "../../pkg/product-settings/contract";
import {
  commandAllowed,
  dependencyFences,
  earlierClientSaid,
  fencesNothing,
  folderCheck,
  onlyFileMark,
  anyStopUnconfirmed,
  FLOW_STOP_INTENT,
  isStop,
  STOP_INTENT,
  STOP_UNCONFIRMED,
  takesAway,
  toMakeAgain,
  unconfirmedStop,
} from "./command-eligibility";
import {
  feedbackPage,
  retainedSetupIntents,
  useSettingsFeedback,
  useSetupIntents,
  useSettingsAttention,
  type FeedbackPage,
} from "../../../apps/desktop/renderer/feedback";
import {
  actionFeedback,
  changeRefusal,
  intention,
  settledEdit,
} from "../../../apps/desktop/renderer/intents";
export { retainedSetupIntents, useSetupIntents, useSettingsAttention };
import type { Intent, WindowSnapshot } from "./contract";
import { engineDown } from "../../pkg/ipc/runtime";
import { Connection } from "../../../apps/desktop/renderer/computer/connection/connection";
import { General, SupportGroup } from "../../../apps/desktop/renderer/general";
import { AppearancePage } from "../../../apps/desktop/renderer/appearance";
import { Shortcuts } from "../../../apps/desktop/renderer/shortcuts";
import { Folders } from "../../../apps/desktop/renderer/computer/folder/folders";
import { folderSetupByWindow } from "../../../apps/desktop/renderer/computer/folder/flow";
import {
  GateNotice,
  type Actions,
  type PageProps,
  type SettingsProps,
} from "../../../apps/desktop/renderer/page";
export type { SettingsProps };

/** Presentation only: mounting, observation and background updates never save. */
export function Settings({
  snapshot,
  facade,
  setupStep,
  setupInputsChanged,
  onSetupInputsChange,
  setupTestActionHost,
  unresolvedSheet,
}: SettingsProps) {
  const configuration = snapshot.configuration;
  const [lastReady, setLastReady] = useState<ProductSettings | null>(() =>
    configuration?.status === "ready" ? configuration.settings : null,
  );
  useEffect(() => {
    if (configuration?.status === "ready") setLastReady(configuration.settings);
  }, [configuration]);
  // Cached presentation preserves mounted drafts only. Command eligibility
  // always uses the actual snapshot, including unavailable configuration.
  const displayedSettings =
    configuration?.status === "ready" ? configuration.settings : lastReady;
  const feedback = useSettingsFeedback(facade);
  const composing = useRef(false);
  const refreshOwner = useRef({ mounted: true, generation: 0 });
  useEffect(() => {
    const owner = refreshOwner.current;
    owner.mounted = true;
    return () => {
      owner.mounted = false;
      owner.generation++;
    };
  }, []);
  const retained = (current: WindowSnapshot) =>
    Object.values(feedback.intents).map(
      (intent) => settledEdit(intent, current) ?? intent,
    );
  // A lost receipt holds everything but the owner's Stop, what takes access away
  // and the support export, which holds and is held by nothing besides its own
  // pending run.
  const permitted = (
    current: WindowSnapshot,
    ...[
      kind,
      workspaceId,
      reduces = kind === "computer.remove-workspace",
    ]: Parameters<Actions["allowed"]>
  ) =>
    (kind === "support.export" ||
      kind === "connector.stop" ||
      reduces ||
      !feedback.unretained) &&
    commandAllowed(current, kind, workspaceId, retained(current), reduces);
  const allowed: Actions["allowed"] = (kind, workspaceId, reduces) =>
    permitted(snapshot, kind, workspaceId, reduces);
  const holding: Intent[] = [];
  const computerFences = dependencyFences(
    snapshot,
    "computer",
    retained(snapshot),
    false,
    false,
    false,
    (intent) => holding.push(intent),
  );
  // Once Farol's check of a saved unknown file outcome has failed, the folders
  // hold no check, like every folder that has not passed one, and nothing here
  // pauses their ordinary check.
  const fileMarkOnly =
    !feedback.unretained && onlyFileMark(snapshot, retained(snapshot));
  // An engine that is down says so itself; no page asks for a refresh then.
  const down = engineDown(snapshot.engine);
  const computerPauseReason = fileMarkOnly
    ? folderCheck(snapshot) === "checking"
      ? "Farol is checking folder access."
      : folderCheck(snapshot) === "stop-unconfirmed"
        ? "The connection stop is not confirmed, so folder access is not checked."
        : null
    : feedback.unretained || computerFences.unknown
      ? (earlierClientSaid(
          [...Object.values(snapshot.intents), ...retained(snapshot)],
          snapshot,
        ) ??
        (anyStopUnconfirmed(snapshot) ||
        Object.values(feedback.intents).some(unconfirmedStop)
          ? STOP_UNCONFIRMED
          : !feedback.unretained &&
              holding.length > 0 &&
              holding.every(toMakeAgain)
            ? "Refresh status before you give more access."
            : "The last action could not be confirmed. Refresh its saved result before continuing; do not repeat it."))
      : computerFences.pending
        ? "Wait for the current check to finish."
        : snapshot.status !== "current" ||
            snapshot.runtime !== "ready" ||
            !snapshot.buildId ||
            configuration?.status !== "ready"
          ? "Farol could not read the current status. Refresh it before continuing."
          : null;
  const actions: Actions = {
    async refresh() {
      const owner = refreshOwner.current;
      const generation = ++owner.generation;
      const destination = facade.getSnapshot().destination;
      const flow = folderSetupByWindow.get(facade);
      const pending = flow?.access.pendingReadback();
      // A change of the folders that the settings show is answered by any read.
      const held = pending
        ? intention(
            pending.command.kind,
            "workspaceId" in pending.command
              ? pending.command.workspaceId
              : undefined,
          )
        : null;
      if (
        !flow ||
        !pending ||
        !facade.refreshReadback ||
        !facade.reconcileWorkspaceReadback
      ) {
        await facade.refresh();
        if (held && facade.getSnapshot().intents[held]?.savedValueRead)
          flow?.access.answeredByRead();
        if (setupStep === "signin") {
          facade.refreshSignInStatus?.();
        } else if (
          setupStep === "attachment" &&
          facade.getSnapshot().destination === destination &&
          actions.allowed("connector.check-attachment")
        ) {
          // Read the existing Go receipt; this command never creates a
          // challenge or opens/sends a ChatGPT test.
          return actions.run({ kind: "connector.check-attachment" });
        }
        return null;
      }
      const receipt = await facade.refreshReadback();
      if (held && facade.getSnapshot().intents[held]?.savedValueRead) {
        flow.access.answeredByRead();
        feedback.changed();
        return null;
      }
      if (
        !owner.mounted ||
        owner.generation !== generation ||
        facade.getSnapshot().destination !== destination ||
        receipt.status !== "adopted" ||
        flow.access.pendingReadback() !== pending
      )
        return null;
      const id = intention(
        pending.command.kind,
        "workspaceId" in pending.command
          ? pending.command.workspaceId
          : undefined,
      );
      const resolved = facade.reconcileWorkspaceReadback(receipt, id, pending);
      if (
        resolved &&
        flow.access.reconcileReadback(
          receipt.configuration.settings,
          receipt.buildId,
        )
      ) {
        feedback.intents[id] = resolved;
        for (const [page, entry] of Object.entries(feedback.pages)) {
          if (entry?.result?.id === id && entry.result.state === "unknown")
            feedback.pages[page as FeedbackPage] = {
              ...entry,
              result: resolved,
              text: actionFeedback(resolved),
            };
        }
        feedback.changed();
      } else if (flow.access.lapseCheck()) {
        // The saved settings were read, so the check holds nothing more.
        facade.lapseFolderCheck?.(id);
        const answered = facade.getSnapshot().intents[id];
        if (answered) feedback.intents[id] = answered;
        for (const [page, entry] of Object.entries(feedback.pages))
          if (entry?.result?.id === id)
            delete feedback.pages[page as FeedbackPage];
        feedback.changed();
      }
      return resolved;
    },
    disabled: !allowed("general.update"),
    computerPauseReason,
    allowed,
    async run(command, admit) {
      const outcome = await actions.runClassified(command, admit);
      return outcome.state === "attempted" ? outcome.result : null;
    },
    async runClassified(command, admit) {
      const current = facade.getSnapshot();
      const page = feedbackPage(current.destination);
      const request = {};
      const report = (text: string, result: Intent | null = null) => {
        // A late reply can update only its own page and request.
        if (feedback.pages[page]?.request !== request) return;
        feedback.pages[page] = {
          request,
          text,
          result,
          origin: current.destination,
        };
        feedback.changed();
      };
      const id = intention(
        command.kind,
        "workspaceId" in command
          ? command.workspaceId
          : "operationId" in command
            ? command.operationId
            : command.kind === "connector.stop" && command.resume
              ? "folders"
              : undefined,
      );
      if (
        composing.current ||
        !permitted(
          current,
          command.kind,
          "workspaceId" in command ? command.workspaceId : undefined,
          takesAway(command),
        )
      ) {
        feedback.pages[page] = {
          request,
          text: "",
          result: null,
          origin: current.destination,
        };
        report(
          "Action not sent. Current state or an unresolved operation prevents this change; refresh to observe the latest status.",
        );
        return { state: "not-sent" };
      }
      if (!ProductConfigurationCommandSchema.safeParse(command).success) {
        feedback.pages[page] = {
          request,
          text: "",
          result: null,
          origin: current.destination,
        };
        report(
          "Check the fields. Paths must be unique relative paths without dot segments; connection fields must match their required format.",
        );
        return { state: "not-sent" };
      }
      if (admit && !admit(current)) {
        feedback.pages[page] = {
          request,
          text: "",
          result: null,
          origin: current.destination,
        };
        report(
          "Action not sent. The workspace or connection changed after this page opened; review its current status before trying a new change.",
        );
        return { state: "not-sent" };
      }
      feedback.pages[page] = {
        request,
        text: "",
        result: null,
        origin: current.destination,
      };
      feedback.intents[id] = {
        id,
        state: "pending",
        code: null,
        inFlight: true,
      };
      report("Saving or checking…", feedback.intents[id]);
      try {
        const result = await facade.configure(command, id);
        // Keep every unresolved dependency, even when a newer independent
        // request owns the page message. Refresh/remount cannot settle it.
        feedback.intents[id] = result;
        // A folder change keeps its own lost Stop, which this one settles.
        if (id === STOP_INTENT && result.state === "applied") {
          folderSetupByWindow.get(facade)?.access.stopConfirmed();
          if (feedback.intents[FLOW_STOP_INTENT]?.state === "unknown")
            delete feedback.intents[FLOW_STOP_INTENT];
        }
        report(
          command.kind === "onboarding.open-help" && result.state === "applied"
            ? "Opened in your default browser. Return to Farol to continue setup."
            : command.kind === "onboarding.open-help" &&
                result.state === "refused"
              ? "Farol could not open that page in your browser."
              : actionFeedback(result),
          result,
        );
        return { state: "attempted", result };
      } catch {
        // Keep a local fence too if an adapter throws before retaining its
        // intent; an export fences nothing even then. A lost Stop is held by
        // its own receipt alone, which a confirmed second Stop replaces.
        const lost: Intent = { id, state: "unknown", code: null };
        const holds = !fencesNothing(id) && !isStop(id);
        feedback.unretained ||= holds;
        feedback.intents[id] = lost;
        report(
          holds
            ? "Outcome unknown. Do not repeat this action; inspect the existing result."
            : actionFeedback(lost),
          lost,
        );
        return { state: "attempted", result: null };
      } finally {
        feedback.changed();
      }
    },
  };
  if (unresolvedSheet)
    return (
      <UnresolvedActionsContent
        snapshot={snapshot}
        facade={facade}
        actions={actions}
      />
    );
  // What a page last said of an action. A sentence that asks for a refresh is
  // not said while none can help.
  const said = feedback.pages[feedbackPage(snapshot.destination)];
  const saidText = !down
    ? said?.text
    : !said?.result
      ? undefined
      : unconfirmedStop(said.result) ||
          (said.result.state === "unknown" &&
            !fencesNothing(said.result.id) &&
            !toMakeAgain(said.result))
        ? "Farol could not confirm the last action; do not repeat it."
        : said.text;
  if (!displayedSettings)
    return (
      <div className="settings-page">
        {!setupStep && <h2>Settings</h2>}
        {!down && (
          <>
            {/* In Setup this is why Continue is dimmed. */}
            <p
              className="notice"
              id={setupStep ? "setup-gate-cause" : undefined}
            >
              Settings are unavailable. Refresh the current state before making
              changes.
            </p>
            <button className="subtle" onClick={() => void actions.refresh()}>
              Refresh status
            </button>
          </>
        )}
        {!setupStep && <SupportGroup actions={actions} />}
        {saidText !== undefined && (
          <p className="description" role="status">
            {saidText}
          </p>
        )}
      </div>
    );
  const openChatGpt = () =>
    facade.navigate({
      area: "chatgpt",
      taskId: "",
      connectionCheckReturn: true,
    });
  const props: PageProps = {
    snapshot,
    facade,
    settings: displayedSettings,
    actions,
    setupStep,
    setupInputsChanged,
    onSetupInputsChange,
    setupTestActionHost,
  };
  const pageFeedback = feedback.pages[feedbackPage(snapshot.destination)];
  const folderReason =
    setupStep === "folders" ? changeRefusal(pageFeedback?.result) : null;
  const gate =
    setupStep && !down
      ? setupStepCheck(
          snapshot,
          setupStep,
          setupInputsChanged &&
            (setupStep === "connection" || setupStep === "attachment"),
          retainedSetupIntents(facade, snapshot),
        )
      : null;
  // A saved connection that is not live still lets the owner go on; its result
  // says what every other place says, not that this Mac is connected.
  const notLive =
    setupStep === "connection" &&
    gate?.state === "success" &&
    connectionPresentation(snapshot, retainedSetupIntents(facade, snapshot))
      .transportNeedsAttention;
  const stepAction = notLive
    ? ({ kind: "refresh", label: "Refresh status" } as const)
    : gate?.action;
  const keepSettings = () =>
    void actions.run({ kind: "computer.keep-settings" });
  // On the overview the step's panel is mounted and hidden.
  const hidden = snapshot.destination.setupStep !== setupStep;
  // The folder change whose reason nothing else on the page says.
  const refusedChange =
    folderReason &&
    gate?.cause !== folderReason &&
    gate?.actionError?.cause !== folderReason
      ? pageFeedback?.result
      : null;
  return (
    <div
      className="settings-page"
      onCompositionStartCapture={() => {
        composing.current = true;
      }}
      onCompositionEndCapture={() => {
        composing.current = false;
      }}
    >
      {!setupStep && !down && configuration?.status !== "ready" ? (
        <div className="notice" role="status">
          <p>Farol could not read the current settings.</p>
          <button
            type="button"
            className="text-button"
            onClick={() => void actions.refresh()}
          >
            Refresh status
          </button>
        </div>
      ) : null}
      {setupStep ? (
        <>
          {setupStep === "folders" ? (
            <Folders {...props} />
          ) : (
            <Connection {...props} />
          )}
          {gate && setupStep !== "attachment" && (
            <GateNotice
              key={snapshot.destination.setupStep}
              facade={facade}
              // A passing step's refusal, or why a change was refused, is
              // another notice's to say: one action makes one alert.
              failures={gate.actionError || refusedChange ? [] : gate.failures}
              unseen={hidden}
              className="setup-gate-status setup-result"
              state={notLive ? "refused" : gate.state}
            >
              <strong>
                {notLive
                  ? connectionWords["needs-attention"]
                  : gate.state === "success" &&
                      (gate.actionError || refusedChange)
                    ? // The saved step still passes; an action over it did not.
                      "An action was refused"
                    : gate.state === "success"
                      ? setupStep === "signin"
                        ? "✓ Sign-in checked"
                        : "Ready to continue"
                      : gate.state === "pending"
                        ? "Checking…"
                        : gate.state === "unknown" && gate.action
                          ? "Check the last result"
                          : gate.state === "refused"
                            ? "This step needs attention"
                            : "Your next step"}
              </strong>
              <p id="setup-gate-cause">
                {notLive
                  ? `The connection is saved, but Farol cannot confirm that it is live. ${snapshot.connectionStatus?.detail ?? ""}`
                  : gate.cause}
              </p>
              {stepAction && (
                <button
                  type="button"
                  className="text-button"
                  disabled={
                    stepAction.kind === "keep" &&
                    !allowed("computer.keep-settings")
                  }
                  onClick={() => {
                    if (stepAction.kind === "refresh") void actions.refresh();
                    else if (stepAction.kind === "keep") keepSettings();
                    else if (stepAction.kind === "chatgpt") openChatGpt();
                    else
                      void actions.run({
                        kind: "onboarding.open-help",
                        destination: stepAction.destination ?? "setup-guide",
                      });
                  }}
                >
                  {stepAction.label}
                </button>
              )}
            </GateNotice>
          )}
          {/* A page that did not open leaves no mark on the step's check. */}
          {said?.result?.id === intention("onboarding.open-help") &&
            said.result.state === "refused" && (
              <p className="description" role="alert">
                {saidText}
              </p>
            )}
          {/* Over a result that is still unknown the gate cannot say why the
              owner's next change was refused. */}
          <GateNotice
            key={`folder:${snapshot.destination.setupStep}`}
            facade={facade}
            failures={
              refusedChange
                ? [
                    // Apart from the gate's own name for the same attempt.
                    `folder:${refusedChange.id}#${snapshot.setupCheckOrder?.[refusedChange.id] ?? 0}`,
                  ]
                : []
            }
            unseen={hidden}
            shown={Boolean(refusedChange)}
            className="setup-result"
          >
            <p>{folderReason}</p>
          </GateNotice>
          <GateNotice
            key={`error:${snapshot.destination.setupStep}`}
            facade={facade}
            failures={gate?.actionError ? gate.failures : []}
            unseen={hidden}
            shown={Boolean(gate?.actionError)}
            className="setup-result setup-action-error"
          >
            <p>{gate?.actionError?.cause}</p>
            <button
              type="button"
              className="text-button"
              disabled={
                gate?.actionError?.action.kind === "keep" &&
                !allowed("computer.keep-settings")
              }
              onClick={() => {
                if (gate?.actionError?.action.kind === "chatgpt") openChatGpt();
                else if (gate?.actionError?.action.kind === "keep")
                  keepSettings();
                else
                  void actions.run({
                    kind: "onboarding.open-help",
                    destination:
                      gate?.actionError?.action.destination ?? "setup-guide",
                  });
              }}
            >
              {gate?.actionError?.action.label}
            </button>
          </GateNotice>
        </>
      ) : (
        <>
          {snapshot.destination.page === "appearance" ? (
            <AppearancePage {...props} />
          ) : snapshot.destination.page === "shortcuts" ? (
            <Shortcuts {...props} />
          ) : snapshot.destination.page === "general" ? (
            <General {...props} />
          ) : null}
          {saidText !== undefined && (
            <p className="description" role="status">
              {saidText}
            </p>
          )}
        </>
      )}
    </div>
  );
}
