import { concernsApp } from "../computer/check/kinds";

// The Setup step that holds the control a refused action is made with.
export function stepOf(kind: string) {
  if (concernsApp(kind)) return "attachment";
  if (kind.startsWith("computer.")) return "folders";
  if (kind.startsWith("connector.")) return "connection";
  if (kind === "chatgpt.verify" || kind === "chatgpt.open-sign-in")
    return "signin";
  return undefined;
}
