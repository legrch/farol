// The closed values of what Home says: its cards draw them.

export type Step = "signin" | "folders" | "connection" | "attachment";

export type Held = Readonly<{
  title: string;
  said: string;
  /** What came of keeping the saved settings, or nothing to say. */
  result: string;
  keep: Readonly<{ disabled: boolean }> | null;
}>;
export type Progress = Readonly<{
  title: string;
  detail: string;
  slowDetail: string;
  action: "view" | "checking" | null;
  /** Farol waits by itself, for as long as ten minutes: nothing is late. */
  waits: boolean;
}>;
export type Problem = Readonly<{
  name: Step | "state" | "evidence";
  label: string | undefined;
  title: string;
  detail: string;
  cause: string | undefined;
  button: string;
  action: Step | "connect" | "refresh";
}>;
export type Steps = Readonly<{
  entries: readonly Readonly<{
    step: Step;
    label: string;
    state: "done" | "current" | "pending";
    current: boolean;
    mark: string | number;
    note: string;
  }>[];
  next: Step;
}>;
export type Status = Readonly<{
  mark: "…" | "✓" | "!";
  attention: boolean;
  title: string;
  text:
    | Readonly<{ said: string | undefined }>
    | Readonly<{ summary: string; workspaces: number; noun: string }>;
  checked: string;
  verification: Readonly<{ name: string; when: string }> | null;
  check: Readonly<{ disabled: boolean }> | null;
  review: Readonly<{ label: string; step: Step }> | null;
}>;
/** The one card under the notices. */
export type Card =
  | Readonly<{ kind: "progress"; progress: Progress }>
  | Readonly<{ kind: "problem"; problem: Problem }>
  | Readonly<{ kind: "steps"; steps: Steps }>
  | Readonly<{ kind: "status"; status: Status }>
  | Readonly<{ kind: "none" }>;
