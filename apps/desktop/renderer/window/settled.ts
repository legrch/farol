// What follows a command once its result is published, in this order.
import type { Intent } from "../../../../src/ui/renderer/contract";
import type { SignIn } from "../chat/session/observation";
import { isConnectorVerifyKey } from "../computer/connection/verifying";
import { completesSetupKey } from "../pages/setup/completion";

export type SettledPorts = Readonly<{
  refresh: () => Promise<void>;
  signin: Pick<SignIn, "afterCommand" | "confirm" | "returnAfterConfirmed">;
  completeSetup: () => void;
}>;

export function afterSettled(
  ports: SettledPorts,
  key: string,
  result: Intent,
): void {
  // A concurrent bootstrap read can supersede the verification response
  // while still containing its earlier settings. Read the authoritative
  // state once more after confirmed completion; never repeat the test.
  if (result.state === "applied" && isConnectorVerifyKey(key))
    void ports.refresh();
  ports.signin.afterCommand(key, result);
  ports.signin.confirm();
  ports.signin.returnAfterConfirmed();
  if (result.state === "applied" && completesSetupKey(key))
    ports.completeSetup();
}
