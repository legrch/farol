import type { Ref } from "react";
import { engineDown } from "../../../../../src/pkg/ipc/runtime";
import type { Intent } from "../../contract/intent";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";

/** What the sheet of checks offers. */
export function FullCheckMenu({
  snapshot,
  facade,
  intent,
  run,
  first,
}: Readonly<{
  snapshot: WindowSnapshot;
  facade: RendererFacade;
  intent: Intent | undefined;
  run(): void;
  /** The button the sheet focuses first. */
  first: Ref<HTMLButtonElement>;
}>) {
  return (
    <>
      <button
        ref={first}
        disabled={snapshot.status !== "current" || Boolean(intent?.inFlight)}
        onClick={run}
      >
        Full check
      </button>
      <button
        disabled={engineDown(snapshot.engine)}
        onClick={() => facade.overlay("deep-test")}
      >
        Previous check results
      </button>
    </>
  );
}
