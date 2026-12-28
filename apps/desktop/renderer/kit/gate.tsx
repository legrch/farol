import type { RendererFacade } from "../contract/facade";
import type { ReactNode } from "react";
import { useState, useEffect } from "react";

// The failures of this window's own actions the owner has been shown.
const told = new WeakMap<RendererFacade, Set<string>>();

/**
 * A result the owner arrives at is a status. It is an alert when it is the
 * failure of an action of theirs that they have not been shown yet, and stays
 * one while it is in front of them.
 */
export function GateNotice({
  facade,
  failures,
  unseen = false,
  shown = true,
  className,
  state,
  awaiting,
  children,
}: {
  facade: RendererFacade;
  failures: readonly string[];
  /** Mounted out of sight: it says nothing and counts nothing as shown. */
  unseen?: boolean;
  shown?: boolean;
  className: string;
  state?: string;
  awaiting?: boolean | undefined;
  children: ReactNode;
}) {
  const [mine] = useState(() => new Set<string>());
  const known = told.get(facade);
  const news =
    !unseen &&
    failures.some((failure) => mine.has(failure) || !known?.has(failure));
  useEffect(() => {
    if (unseen) return;
    const seen = told.get(facade) ?? new Set<string>();
    told.set(facade, seen);
    for (const failure of failures)
      if (!seen.has(failure)) {
        seen.add(failure);
        mine.add(failure);
      }
  });
  return shown ? (
    <div
      className={className}
      role={news ? "alert" : "status"}
      data-result-state={state}
      data-confirmation-pending={awaiting}
    >
      {children}
    </div>
  ) : null;
}
