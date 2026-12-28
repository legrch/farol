import { useEffect, useState } from "react";
import type { WindowSnapshot } from "../../../../src/ui/renderer/contract";
import { versionDetails } from "./model";

/** The version at the foot of the sidebar, and its build details. */
export function Version({ snapshot }: Readonly<{ snapshot: WindowSnapshot }>) {
  const [pinned, setPinned] = useState(false);
  const [dismissed, setDismissed] = useState(false);
  // Escape unpins the details wherever the focus is.
  useEffect(() => {
    const listener = (event: KeyboardEvent) => {
      if (event.isComposing || event.repeat) return;
      if (event.key === "Escape") setPinned(false);
    };
    window.addEventListener("keydown", listener);
    return () => window.removeEventListener("keydown", listener);
  }, []);
  const details = versionDetails(snapshot);
  if (!details) return null;
  return (
    <button
      type="button"
      className="rail-version"
      aria-label={`Farol ${details.version} build details`}
      aria-describedby="version-build-details"
      aria-expanded={pinned}
      data-dismissed={dismissed}
      onMouseEnter={() => setDismissed(false)}
      onFocus={() => setDismissed(false)}
      onClick={() => {
        setPinned(!pinned);
        setDismissed(pinned);
      }}
      onBlur={() => {
        setPinned(false);
        setDismissed(true);
      }}
      onKeyDown={(event) => {
        if (event.key === "Escape") {
          setPinned(false);
          setDismissed(true);
        }
      }}
    >
      <span className="rail-version-label">
        v{details.version}
        {snapshot.environment === "dev" ? " · Dev" : ""}
      </span>
      <span className="rail-version-compact" aria-hidden="true">
        {details.version}
      </span>
      <span
        id="version-build-details"
        className="rail-version-tooltip"
        role="tooltip"
      >
        {details.text}
      </span>
    </button>
  );
}
