// The way back to setup from the sign-in it sent the owner to.
import type { Destination } from "../../contract/destination";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import type { Change } from "../../kit/change";
import type { SignIn } from "./observation";

export type BackPorts = Readonly<{
  snapshot: () => WindowSnapshot;
  patch: (change: Change) => void;
  disposed: () => boolean;
  navigate: (destination: Partial<Destination>) => void;
  configure: RendererFacade["configure"];
  signin: Pick<SignIn, "clearReturnAttempt">;
}>;

export function returnToSetup(ports: BackPorts): void {
  const { setupSignInReturn: destination, update } = ports.snapshot();
  if (!destination || ports.disposed() || update.phase === "applying") return;
  ports.signin.clearReturnAttempt();
  // Navigation remains available even when command evidence is stale or an
  // earlier effect is unknown. Explicit return consumes any continuation.
  ports.patch({ setupSignInReturn: null });
  ports.navigate(destination);
  void ports.configure(
    { kind: "chatgpt.sign-in-return" },
    "settings:chatgpt.sign-in-return:",
  );
}
