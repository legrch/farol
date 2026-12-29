// The saved confirmation of an earlier test, as the page reads it: on request,
// and by itself once per visit while it waits for one.
import { useCallback, useEffect, useRef, useState } from "react";
import type { Destination } from "../../contract/destination";
import type { RendererFacade } from "../../contract/facade";
import type { Actions } from "../../command/dispatch/actions";
import { readConfirmation } from "./confirm";
import { confirmationReadMade, noteConfirmationRead } from "./flow";

export function useConfirmation(actions: Actions, busy: { current: boolean }) {
  const reading = useRef(false);
  const [refreshing, setRefreshing] = useState(false);
  const [told, setTold] = useState<string | null>(null);
  const check = useCallback(
    () =>
      readConfirmation({
        busy,
        reading,
        refreshing: setRefreshing,
        told: setTold,
        refresh: () => actions.refresh(),
      }),
    [actions, busy],
  );
  return { refreshing, told, check };
}

export function useRecheck(
  facade: RendererFacade,
  destination: Destination,
  {
    waiting,
    pending,
    observable,
    binding,
  }: Readonly<{
    waiting: boolean;
    pending: boolean | undefined;
    observable: boolean;
    binding: string;
  }>,
  check: () => Promise<void>,
): void {
  useEffect(() => {
    if (
      !waiting ||
      !pending ||
      !observable ||
      confirmationReadMade(facade, binding, destination)
    )
      return;
    noteConfirmationRead(facade, binding, destination);
    void check();
  }, [waiting, pending, observable, facade, binding, destination, check]);
}
