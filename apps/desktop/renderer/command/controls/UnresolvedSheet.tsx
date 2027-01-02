import { useActions } from "../dispatch/owner";
import type { SettingsProps } from "../dispatch/actions";
import { UnresolvedActionsContent } from "./UnresolvedActionsContent";

/** The sheet over any page: it sends what it offers by itself. */
export function UnresolvedSheet({ snapshot, facade }: SettingsProps) {
  const { actions } = useActions(snapshot, facade);
  return (
    <UnresolvedActionsContent
      snapshot={snapshot}
      facade={facade}
      actions={actions}
    />
  );
}
