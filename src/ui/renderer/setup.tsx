import { useEffect, useRef, useState } from "react";
import { setupStepCheck } from "./setup-gate";
import type { RendererFacade, WindowSnapshot } from "./contract";
import { engineDown } from "../../pkg/ipc/runtime";
import { connectorAppTested } from "../../pkg/product-settings/connector-app-selection";
import { Settings, retainedSetupIntents, useSetupIntents } from "./settings";
import { setupChecklist } from "./setup-navigation";
import { signInPresentation } from "./sign-in-presentation";
import { adjacentSetupSection, visibleSetupSection } from "./setup-checklist";
import type { SetupSection } from "./setup-checklist";

type Props = {
  snapshot: WindowSnapshot;
  facade: RendererFacade;
  onInputsChanged?: (dirty: boolean) => void;
};
const context: Record<SetupSection, { title: string; description: string }> = {
  overview: {
    title: "Welcome to Farol",
    description:
      "Let ChatGPT work with workspaces on this Mac. Setup takes about five minutes, and every step checks itself.",
  },
  signin: {
    title: "Sign in to ChatGPT",
    description:
      "Use your own ChatGPT account. Farol checks sign-in before you continue.",
  },
  folders: {
    title: "Choose workspaces",
    description:
      "Farol enforces the workspace access you approve here. ChatGPT manages action confirmations.",
  },
  connection: {
    title: "Connect this Mac",
    description: "You need two things from OpenAI: a tunnel ID and its key.",
  },
  attachment: {
    title: "4. Add Farol to ChatGPT",
    description:
      "Create the app in ChatGPT with your tunnel, then test it end to end.",
  },
};
/** Inline, read-only progress. Navigation cannot bypass a step's check. */
export function SetupNavigation({
  snapshot,
  facade,
  inputsChanged = false,
  onNavigate,
}: Props & {
  inputsChanged?: boolean;
  onNavigate: (step: SetupSection) => void;
}) {
  const local = useSetupIntents(facade, snapshot);
  const selected = visibleSetupSection(snapshot.destination.setupStep);
  return (
    <ol className="setup-progress" aria-label="Setup progress">
      <li>
        <button
          type="button"
          className="setup-progress-step"
          aria-current={selected === "overview" ? "step" : undefined}
          onClick={() => onNavigate("overview")}
        >
          Overview
        </button>
      </li>
      {setupChecklist(snapshot, inputsChanged, local).entries.map(
        (entry, index) => (
          <li key={entry.step} data-check-state={entry.state}>
            <button
              type="button"
              className="setup-progress-step"
              aria-label={`${index + 1}. ${entry.label}${entry.state === "verified" ? ", completed" : ""}`}
              aria-current={entry.step === selected ? "step" : undefined}
              onClick={() => onNavigate(entry.step)}
            >
              <span aria-hidden="true">
                {entry.state === "verified" && entry.step !== selected
                  ? "✓"
                  : index + 1}
              </span>{" "}
              {entry.label}
            </button>
          </li>
        ),
      )}
    </ol>
  );
}
// The overview's guide link. A refusal is said until the section goes.
function SetupGuide({ facade }: Pick<Props, "facade">) {
  const [refused, setRefused] = useState(false);
  return (
    <>
      <button
        type="button"
        className="text-button"
        onClick={() => {
          setRefused(false);
          void facade
            .configure(
              { kind: "onboarding.open-help", destination: "setup-guide" },
              "setup:guide",
            )
            .then((result) => setRefused(result.state === "refused"));
        }}
      >
        Read the setup guide
      </button>
      {refused && (
        <p role="alert">
          Farol could not open the setup guide in your browser.
        </p>
      )}
    </>
  );
}

export function Setup({ snapshot, facade, onInputsChanged }: Props) {
  const root = useRef<HTMLDivElement>(null);
  const step = visibleSetupSection(snapshot.destination.setupStep);
  // A step moved to is read from its title.
  const title = useRef<HTMLHeadingElement>(null);
  const shown = useRef(step);
  useEffect(() => {
    if (shown.current === step) return;
    shown.current = step;
    title.current?.focus({ preventScroll: true });
  }, [step]);
  const [inputsChanged, setInputsChanged] = useState(false);
  useEffect(() => () => onInputsChanged?.(false), [onInputsChanged]);
  const changed = useRef(false);
  const [testActionHost, setTestActionHost] = useState<HTMLElement | null>(
    null,
  );
  const local = useSetupIntents(facade, snapshot);
  const checklist = setupChecklist(snapshot, inputsChanged, local);
  // A finished setup stays finished; its sign-in line says what the page is.
  const signedOut = signInPresentation(snapshot, local).label === "Signed out";
  const finishPending =
    snapshot.intents["settings:setup.progress:"]?.state === "pending";
  const completedCount = checklist.entries.filter(
    (entry) => entry.state === "verified",
  ).length;
  const returnDestination = snapshot.setupReturn ?? { area: "home" as const };
  const returnLabel = `Back to ${{ home: "Home", chatgpt: "ChatGPT", activity: "Activity", settings: "Settings", setup: "Setup" }[returnDestination.area]}`;
  const previous = adjacentSetupSection(step, -1);
  const next = adjacentSetupSection(step, 1);
  function navigateToStep(setupStep: SetupSection) {
    // Shell owns scrolling in this main element and remembers per-destination
    // positions. Reset it before changing setup destination so a reviewed step
    // opens at its title even when the previous step was scrolled down.
    const stage = root.current?.closest<HTMLElement>("main.stage");
    if (stage) {
      stage.scrollTop = 0;
      stage.scrollLeft = 0;
    }
    facade.navigate({ area: "setup", setupStep });
  }
  // The overview sums up checks that cannot be made while the engine is down.
  const unchecked = step === "overview" && engineDown(snapshot.engine);
  const passed =
    step !== "overview" &&
    setupStepCheck(
      snapshot,
      step,
      inputsChanged && (step === "connection" || step === "attachment"),
      local,
    ).allowed;
  const dimmed =
    !checklist.completed &&
    (!passed || (step === "attachment" && !checklist.ready));
  return (
    <div ref={root} className="setup-page setup-wizard" data-setup-step={step}>
      <SetupNavigation
        snapshot={snapshot}
        facade={facade}
        inputsChanged={inputsChanged}
        onNavigate={navigateToStep}
      />
      <header className="setup-wizard-intro">
        <h1 ref={title} tabIndex={-1}>
          {step === "overview" && (checklist.completed || completedCount > 0)
            ? "Your setup"
            : context[step].title}
        </h1>
        {!unchecked && (
          <p className="description">
            {step === "overview" && (checklist.completed || completedCount > 0)
              ? checklist.completed
                ? "Setup is complete. Current connection checks are shown on Home."
                : "Your progress is saved. Review any step or finish the remaining setup."
              : context[step].description}
          </p>
        )}
      </header>
      {step === "overview" && !unchecked && (
        <section className="setup-welcome" aria-label="Setup overview">
          <div className="setup-overview-summary" role="status">
            <strong>
              {checklist.completed
                ? "Setup complete"
                : `${completedCount} of 4 steps ready`}
            </strong>
            <p className="description">
              {checklist.completed
                ? "Your setup is saved. View Home for the current connection status."
                : checklist.ready
                  ? "Everything is ready. You can review any step."
                  : checklist.entries
                        .slice(0, 3)
                        .every((entry) => entry.state === "verified")
                    ? "Your Mac is ready. Confirm the app in ChatGPT to finish setup."
                    : "Follow the steps below. Your progress is saved as you go."}
            </p>
          </div>
          <ol>
            {checklist.entries.map((entry, index) => (
              <li key={entry.step} data-check-state={entry.state}>
                <button
                  type="button"
                  className="setup-overview-step"
                  aria-label={entry.label}
                  aria-describedby={`setup-overview-${entry.step}-state setup-overview-${entry.step}-status`}
                  onClick={() => navigateToStep(entry.step)}
                >
                  <span className="setup-overview-marker" aria-hidden="true">
                    {entry.state === "verified" ? "✓" : index + 1}
                  </span>
                  <span className="setup-overview-copy">
                    <strong>{entry.label}</strong>
                    <span
                      className="description"
                      id={`setup-overview-${entry.step}-status`}
                    >
                      {checklist.completed
                        ? {
                            signin: signedOut
                              ? "ChatGPT is signed out. Open this step to sign in."
                              : "Sign-in completed during setup",
                            folders: "Workspaces selected during setup",
                            connection: "Mac connected during setup",
                            attachment:
                              snapshot.configuration?.status === "ready" &&
                              connectorAppTested(
                                snapshot.configuration.settings.connectors
                                  .secureMcp,
                              )
                                ? "App added and tested in ChatGPT"
                                : "App added in ChatGPT",
                          }[entry.step]
                        : entry.liveState === "verified"
                          ? {
                              signin: "Signed in to ChatGPT",
                              folders: "Workspace access checked",
                              connection: "Connected",
                              attachment: "App confirmed in ChatGPT",
                            }[entry.step]
                          : entry.liveState === "pending"
                            ? "Checking…"
                            : entry.liveState === "unknown"
                              ? "Waiting for confirmation"
                              : {
                                  signin: "Sign in with your ChatGPT account",
                                  folders: "Choose folders for ChatGPT",
                                  connection:
                                    "Connect this Mac with your tunnel",
                                  attachment:
                                    "Add your app and confirm the connection",
                                }[entry.step]}
                    </span>
                  </span>
                  <span
                    className="setup-overview-state"
                    id={`setup-overview-${entry.step}-state`}
                  >
                    {checklist.completed
                      ? signedOut && entry.step === "signin"
                        ? "Sign in"
                        : "Completed"
                      : entry.liveState === "verified"
                        ? "Ready"
                        : entry.liveState === "pending"
                          ? "Checking"
                          : entry.liveState === "needed"
                            ? "Set up"
                            : "Review"}
                  </span>
                </button>
              </li>
            ))}
          </ol>
          {!checklist.completed && (
            <button
              type="button"
              className="primary"
              onClick={() =>
                navigateToStep(
                  checklist.entries.find((entry) => entry.state !== "verified")
                    ?.step ?? "attachment",
                )
              }
            >
              {checklist.completed || checklist.ready
                ? "Review setup"
                : checklist.entries.some((entry) => entry.state === "verified")
                  ? "Continue setup"
                  : "Start setup"}
            </button>
          )}
          <SetupGuide facade={facade} />
        </section>
      )}
      {/* Preserve connection drafts and unresolved receipts across step navigation. */}
      <div className="setup-panel" hidden={step === "overview"}>
        <Settings
          snapshot={snapshot}
          facade={facade}
          setupStep={step === "overview" ? "connection" : step}
          setupInputsChanged={inputsChanged}
          setupTestActionHost={testActionHost}
          onSetupInputsChange={(dirty) => {
            changed.current = dirty;
            setInputsChanged(dirty);
            onInputsChanged?.(dirty);
          }}
        />
      </div>
      {snapshot.intents["settings:setup.progress:"]?.code ===
        "SETUP_INCOMPLETE" && (
        <p role="status">Finish the remaining steps before using Farol.</p>
      )}
      {step !== "overview" && (
        <footer className="setup-wizard-footer">
          <button
            type="button"
            className="subtle"
            onClick={() => navigateToStep(previous ?? "overview")}
          >
            Previous step
          </button>
          {step === "attachment" &&
          (checklist.completed || (!checklist.ready && !finishPending)) ? (
            <div ref={setTestActionHost} className="setup-test-action-slot" />
          ) : (
            <button
              type="button"
              className="primary"
              disabled={dimmed}
              aria-describedby={
                !dimmed
                  ? undefined
                  : engineDown(snapshot.engine)
                    ? "engine-notice"
                    : step === "attachment"
                      ? "setup-test-blocked"
                      : "setup-gate-cause"
              }
              onClick={async () => {
                const latest = facade.getSnapshot();
                if (
                  latest.destination.area !== "setup" ||
                  visibleSetupSection(latest.destination.setupStep) !== step
                )
                  return;
                if (
                  latest.configuration?.status === "ready" &&
                  latest.configuration.settings.setup.journey.dismissed
                ) {
                  if (next) navigateToStep(next);
                  else
                    facade.navigate(
                      latest.setupReturn ?? {
                        area: "home",
                        homeView: "overview",
                        homeSelection: null,
                      },
                    );
                  return;
                }
                const local = retainedSetupIntents(facade, latest);
                const current = setupChecklist(latest, changed.current, local);
                if (
                  !setupStepCheck(
                    latest,
                    step,
                    changed.current &&
                      (step === "connection" || step === "attachment"),
                    local,
                  ).allowed
                )
                  return;
                if (next) navigateToStep(next);
                else if (current.ready) {
                  const result = await facade.configure(
                    {
                      kind: "setup.progress",
                      currentStep: "connect",
                      dismissed: true,
                    },
                    "settings:setup.progress:",
                  );
                  const saved = facade.getSnapshot();
                  if (
                    result.state === "applied" &&
                    saved.configuration?.status === "ready" &&
                    saved.configuration.settings.setup.journey.dismissed &&
                    saved.destination === latest.destination
                  )
                    facade.navigate({
                      area: "home",
                      homeView: "overview",
                      homeSelection: null,
                    });
                }
              }}
            >
              {checklist.completed
                ? next
                  ? "Next"
                  : returnLabel
                : next
                  ? "Continue"
                  : "Start using Farol"}
            </button>
          )}
        </footer>
      )}
    </div>
  );
}
