// A place the window can show.
import type {
  NavigationArea,
  SettingsPage,
  HomeView,
  SetupStep,
} from "../navigation/destinations";

export type Destination = Readonly<{
  area: NavigationArea;
  page: SettingsPage;
  taskId: string;
  homeView?: HomeView;
  homeSelection?: Readonly<{
    kind: "task" | "activity" | "attention";
    id: string;
    turnId?: string;
  }> | null;
  setupStep?: SetupStep;
  /** Window-local return path for the explicitly started connection check. */
  connectionCheckReturn?: true;
  activityId?: string | null;
  /** Workspace presentation selection only; never an active Computer binding. */
  workspaceId?: string | null;
}>;
