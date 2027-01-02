// The frame of a setup step: the view of its entity, and under it what the gate
// says of the step and what an action over it was refused for.
import type { ComponentType } from "react";
import { engineDown } from "../../../ipc/shell/runtime";
import { SignInStep } from "../../chat/session/SignInStep";
import type { SetupCheckpoint } from "../../checkpoint/model";
import { AddToChatGPT } from "../../computer/check/AddToChatGPT";
import { Connection } from "../../computer/connection/Connection";
import { connectionPresentation } from "../../computer/connection/model";
import { Folders } from "../../computer/folder/Folders";
import {
  retainedSetupIntents,
  type PageFeedback,
} from "../../command/feedback/feedback";
import { changeRefusal } from "../../command/feedback/words";
import { intention } from "../../command/dispatch/intents";
import { GateNotice } from "../../kit/GateNotice";
import { type PageProps } from "../../command/dispatch/actions";
import { connectionWords } from "../../../ipc/computer/tone";
import { setupStepCheck, stepInputsChanged } from "./gate";

const views: Readonly<Record<SetupCheckpoint, ComponentType<PageProps>>> = {
  signin: SignInStep,
  folders: Folders,
  connection: Connection,
  attachment: AddToChatGPT,
};

export function Step({
  said,
  saidText,
  ...props
}: PageProps & {
  setupStep: SetupCheckpoint;
  /** What this page last said of an action, and how it is told now. */
  said: PageFeedback | undefined;
  saidText: string | undefined;
}) {
  const { snapshot, facade, actions, setupStep, setupInputsChanged } = props;
  const View = views[setupStep];
  const local = retainedSetupIntents(facade, snapshot);
  const openChatGpt = () =>
    facade.navigate({
      area: "chatgpt",
      taskId: "",
      connectionCheckReturn: true,
    });
  const folderReason =
    setupStep === "folders" ? changeRefusal(said?.result) : null;
  const gate = !engineDown(snapshot.engine)
    ? setupStepCheck(
        snapshot,
        setupStep,
        stepInputsChanged(setupStep, setupInputsChanged === true),
        local,
      )
    : null;
  // A saved connection that is not live still lets the owner go on; its result
  // says what every other place says, not that this Mac is connected.
  const notLive =
    setupStep === "connection" &&
    gate?.state === "success" &&
    connectionPresentation(snapshot).transportNeedsAttention;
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
      ? said?.result
      : null;
  return (
    <>
      <View {...props} />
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
              : gate.state === "success" && (gate.actionError || refusedChange)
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
                !actions.allowed("computer.keep-settings")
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
            !actions.allowed("computer.keep-settings")
          }
          onClick={() => {
            if (gate?.actionError?.action.kind === "chatgpt") openChatGpt();
            else if (gate?.actionError?.action.kind === "keep") keepSettings();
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
  );
}
