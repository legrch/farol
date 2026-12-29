import type { Kind } from "../../command/admission/kind";

/** The actions whose goal the passing step proves. */
export const provenByCheck = [
  "connector.verify-app",
  "connector.verify-separate-app",
  "connector.check-attachment",
] as const;

/** The commands about the app in ChatGPT and what it reached. */
export const appCommands = [
  "connector.select-chatgpt-app",
  ...provenByCheck,
] as const;
export function concernsApp(kind: string): boolean {
  return (appCommands as readonly string[]).includes(kind);
}

/** The commands that look again at what an earlier test left. */
export function readsAppTest(kind: Kind): boolean {
  return (
    kind === "connector.check-attachment" ||
    kind === "connector.verify-separate-app"
  );
}
