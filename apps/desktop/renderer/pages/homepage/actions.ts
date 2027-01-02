// The commands the page sends, and what it holds of each while it runs and
// after.
import { useState } from "react";
import { commandAllowed } from "../../command/admission/allowed";
import { retainedSetupIntents } from "../../command/feedback/feedback";
import { changeHeld } from "../../computer/settings/held";
import type { RendererFacade } from "../../contract/facade";
import { checkOutcome, keepOutcome } from "./outcomes";

export function useHomeActions(facade: RendererFacade) {
  const [checking, setChecking] = useState(false);
  const [checkResult, setCheckResult] = useState<string | null>(null);
  const [keepResult, setKeepResult] = useState("");
  const [connecting, setConnecting] = useState(false);
  async function checkNow() {
    const latest = facade.getSnapshot();
    if (
      checking ||
      !commandAllowed(
        latest,
        "connector.check-health",
        undefined,
        retainedSetupIntents(facade, latest),
      )
    )
      return;
    setChecking(true);
    try {
      const result = await facade.configure(
        { kind: "connector.check-health" },
        "settings:connector.check-health:",
      );
      setCheckResult(checkOutcome(result, new Date()));
    } finally {
      setChecking(false);
    }
  }
  async function keepSettings() {
    const latest = facade.getSnapshot();
    // The card may be of a change that is no longer held.
    if (
      !changeHeld(latest) ||
      !commandAllowed(
        latest,
        "computer.keep-settings",
        undefined,
        retainedSetupIntents(facade, latest),
      )
    )
      return;
    setKeepResult("");
    const result = await facade.configure(
      { kind: "computer.keep-settings" },
      "settings:computer.keep-settings:",
    );
    const said = keepOutcome(result);
    if (said !== null) setKeepResult(said);
  }
  // The one step where Farol will not connect by itself: a repair of what was
  // saved. A step that cannot be taken here opens the page that says why.
  async function connectNow() {
    const latest = facade.getSnapshot();
    const review = () =>
      facade.navigate({ area: "setup", setupStep: "connection" });
    if (
      !commandAllowed(
        latest,
        "connector.repair",
        undefined,
        retainedSetupIntents(facade, latest),
      )
    )
      return review();
    setConnecting(true);
    try {
      const result = await facade.configure(
        { kind: "connector.repair" },
        "settings:connector.repair:",
      );
      if (result.state !== "applied") review();
    } finally {
      setConnecting(false);
    }
  }
  return {
    checking,
    checkResult,
    keepResult,
    connecting,
    checkNow,
    keepSettings,
    connectNow,
  };
}
