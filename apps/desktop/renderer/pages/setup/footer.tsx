import type { SetupPage } from "./model";
import type { SetupSection } from "../../checkpoint/sections";

/** The way between the steps. */
export function SetupFooter({
  footer,
  testActionHost,
  onNavigate,
  onAdvance,
}: {
  footer: NonNullable<SetupPage["footer"]>;
  /** Takes the place where the last step puts its own button. */
  testActionHost: (element: HTMLElement | null) => void;
  onNavigate: (step: SetupSection) => void;
  onAdvance: () => void;
}) {
  return (
    <footer className="setup-wizard-footer">
      <button
        type="button"
        className="subtle"
        onClick={() => onNavigate(footer.previous)}
      >
        Previous step
      </button>
      {footer.testAction ? (
        <div ref={testActionHost} className="setup-test-action-slot" />
      ) : (
        <button
          type="button"
          className="primary"
          disabled={footer.dimmed}
          aria-describedby={footer.describedBy}
          onClick={onAdvance}
        >
          {footer.label}
        </button>
      )}
    </footer>
  );
}
