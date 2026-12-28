// One line of the unresolved actions.
export type UnresolvedAction = Readonly<{
  id: string;
  label: string;
  cause: string;
  state: "pending" | "unknown";
  at?: number;
  code?: string | null;
  inProgress?: boolean;
}>;
