// What the step of the setup page holds. It stays mounted on the overview, so
// that drafts and unresolved receipts live across the steps.
import { engineDown } from "../../../ipc/shell/runtime";
import { useActions } from "../../command/dispatch/owner";
import { unavailableText } from "../../command/controls/unavailable";
import type { PageProps } from "../../command/dispatch/actions";
import { Step } from "./Step";

type Props = Pick<
  PageProps,
  | "snapshot"
  | "facade"
  | "setupInputsChanged"
  | "onSetupInputsChange"
  | "setupTestActionHost"
> &
  Readonly<{ setupStep: NonNullable<PageProps["setupStep"]> }>;

export function SetupPanel({ setupStep, ...given }: Props) {
  const { snapshot, facade } = given;
  const { actions, settings, said, saidText, composition } = useActions(
    snapshot,
    facade,
    setupStep,
  );
  // An engine that is down says so itself; no page asks for a refresh then.
  const down = engineDown(snapshot.engine);
  if (!settings)
    return (
      <div className="settings-page">
        {!down && (
          <>
            {/* In Setup this is why Continue is dimmed. */}
            <p className="notice" id="setup-gate-cause">
              {unavailableText(snapshot.configuration)}
            </p>
            <button className="subtle" onClick={() => void actions.refresh()}>
              Refresh status
            </button>
          </>
        )}
        {saidText !== undefined && (
          <p className="description" role="status">
            {saidText}
          </p>
        )}
      </div>
    );
  return (
    <div className="settings-page" {...composition}>
      <Step
        {...given}
        setupStep={setupStep}
        settings={settings}
        actions={actions}
        said={said}
        saidText={saidText}
      />
    </div>
  );
}
