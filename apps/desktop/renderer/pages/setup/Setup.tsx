// The setup page: it leads through the steps of sign-in, the folders, the
// connection and the check in ChatGPT, each of which knows when it is done.
import { useEffect, useRef, useState } from "react";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import {
  retainedSetupIntents,
  useSetupIntents,
} from "../../command/feedback/feedback";
import { advance } from "./advance";
import { SetupFooter } from "./SetupFooter";
import { setupPage } from "./model";
import { SetupPanel } from "./SetupPanel";
import { SetupOverview } from "./SetupOverview";
import { SetupProgress } from "./SetupProgress";
import type { SetupSection } from "../../checkpoint/sections";

type Props = {
  snapshot: WindowSnapshot;
  facade: RendererFacade;
  onInputsChanged?: (dirty: boolean) => void;
};

export function Setup({ snapshot, facade, onInputsChanged }: Props) {
  const root = useRef<HTMLDivElement>(null);
  const [inputsChanged, setInputsChanged] = useState(false);
  const local = useSetupIntents(facade, snapshot);
  const page = setupPage(snapshot, inputsChanged, local);
  const { step } = page;
  // A step moved to is read from its title.
  const title = useRef<HTMLHeadingElement>(null);
  const shown = useRef(step);
  useEffect(() => {
    if (shown.current === step) return;
    shown.current = step;
    title.current?.focus({ preventScroll: true });
  }, [step]);
  const changed = useRef(false);
  function reportInputs(dirty: boolean) {
    changed.current = dirty;
    setInputsChanged(dirty);
    facade.setupInputs?.(dirty);
    onInputsChanged?.(dirty);
  }
  useEffect(
    () => () => {
      facade.setupInputs?.(false);
      onInputsChanged?.(false);
    },
    [facade, onInputsChanged],
  );
  // These views hold no draft: one typed on an earlier step went with its view.
  useEffect(() => {
    if (step !== "signin" && step !== "folders") return;
    changed.current = false;
    setInputsChanged(false);
    facade.setupInputs?.(false);
    onInputsChanged?.(false);
  }, [step, facade, onInputsChanged]);
  const [testActionHost, setTestActionHost] = useState<HTMLElement | null>(
    null,
  );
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
  return (
    <div ref={root} className="setup-page setup-wizard" data-setup-step={step}>
      <SetupProgress
        entries={page.entries}
        selected={step}
        onNavigate={navigateToStep}
      />
      <header className="setup-wizard-intro">
        <h1 ref={title} tabIndex={-1}>
          {page.title}
        </h1>
        {page.description !== null && (
          <p className="description">{page.description}</p>
        )}
      </header>
      {page.overview && (
        <SetupOverview
          overview={page.overview}
          facade={facade}
          onNavigate={navigateToStep}
        />
      )}
      {/* Preserve connection drafts and unresolved receipts across step navigation. */}
      <div className="setup-panel" hidden={step === "overview"}>
        <SetupPanel
          snapshot={snapshot}
          facade={facade}
          setupStep={step === "overview" ? "connection" : step}
          setupInputsChanged={inputsChanged}
          setupTestActionHost={testActionHost}
          onSetupInputsChange={reportInputs}
        />
      </div>
      {page.incomplete && (
        <p role="status">Finish the remaining steps before using Farol.</p>
      )}
      {step !== "overview" && page.footer && (
        <SetupFooter
          footer={page.footer}
          testActionHost={setTestActionHost}
          onNavigate={navigateToStep}
          onAdvance={() =>
            void advance(
              {
                facade,
                local: (latest) => retainedSetupIntents(facade, latest),
                inputsChanged: () => changed.current,
                goTo: navigateToStep,
              },
              step,
            )
          }
        />
      )}
    </div>
  );
}
