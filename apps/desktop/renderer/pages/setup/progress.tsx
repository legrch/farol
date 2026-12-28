import type { SetupChecklistEntry } from "./sections";
import type { SetupSection } from "../../checkpoint/sections";

/** Inline, read-only progress. Navigation cannot bypass a step's check. */
export function SetupProgress({
  entries,
  selected,
  onNavigate,
}: {
  entries: readonly SetupChecklistEntry[];
  selected: SetupSection;
  onNavigate: (step: SetupSection) => void;
}) {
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
      {entries.map((entry, index) => (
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
      ))}
    </ol>
  );
}
