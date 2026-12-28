// The notice of a saved change that something holds.
import { KEEP_SETTINGS } from "../../computer/settings/held";
import type { Held } from "./kinds";

export function HeldCard({ held, onKeep }: { held: Held; onKeep: () => void }) {
  return (
    <section
      className="home-status-card home-health-warning"
      role="status"
      aria-label="Access change not recorded"
    >
      <div>
        <h2>{held.title}</h2>
        <p>{held.said}</p>
        {held.result ? <p>{held.result}</p> : null}
      </div>
      {held.keep ? (
        <button disabled={held.keep.disabled} onClick={onKeep}>
          {KEEP_SETTINGS}
        </button>
      ) : null}
    </section>
  );
}
