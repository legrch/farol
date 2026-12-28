// What a command leans on, and which of them hold each other up.
import { ProductConfigurationCommandSchema } from "../../../../src/pkg/product-settings/contract";
import { concernsApp } from "../computer/check/kinds";
import { isConnectorVerifyKey } from "../computer/connection/verifying";
import type { Kind } from "./kind";
import { showsBrowser } from "../chat/session/browser";

export type Dependency =
  "computer" | "chat" | "model" | "attachment" | "shared";
const everyKind = new Set<string>(
  ProductConfigurationCommandSchema.options.map(
    (option) => option.shape.kind.value,
  ),
);
/** Whether the contract has a command of that kind. */
export function isCommand(kind: string): boolean {
  return everyKind.has(kind);
}
const modelCommands = new Set<Kind>(["model.rollback"]);

// This is presentation admission, never owner authority. Dependency proof:
// configuration/dispatch.ts configureAdmittedProduct's model case touches the
// Codex config only; browser presentation/toggle do not save ProductSettings.
// Sign-in/verify DO call markSetupVisited/recordChatGptObservation -> commit,
// so their uncertain replies stay shared, even though ChatGPT is optional.
export function intentDependency(id: string): Dependency {
  const match = /^settings:([^:]+):([^:]*)$/u.exec(id);
  if (!match || !isCommand(match[1]!)) return "shared";
  const kind = match[1] as Kind;
  // This command's uncertain external Send has its own durable pending flag.
  // It is not evidence of an uncertain credential/settings write.
  if (isConnectorVerifyKey(id)) return "attachment";
  if (match[2] === "" && modelCommands.has(kind)) return "model";
  if (match[2] === "" && showsBrowser(kind)) return "chat";
  // Computer/connector commands can save the shared document or withdraw its
  // publication. Unknown foreign IDs and new/unproven commands fail closed.
  return "shared";
}
export function commandDependency(kind: Kind): Dependency {
  if (kind === "connector.test-connection" || concernsApp(kind))
    return "attachment";
  if (modelCommands.has(kind)) return "model";
  if (showsBrowser(kind) || kind.startsWith("chatgpt.")) return "chat";
  if (kind.startsWith("computer.") || kind.startsWith("connector."))
    return "computer";
  return "shared";
}
export function conflicts(source: Dependency, target: Dependency): boolean {
  return source === "shared" || target === "shared" || source === target;
}
