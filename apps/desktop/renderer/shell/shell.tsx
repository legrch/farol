import { useRef, useState } from "react";
import type { CSSProperties } from "react";
import { shellGeometry } from "../../../../src/pkg/shell-layout/geometry";
import { useRenderer } from "../../../../src/ui/renderer/services";
import type { ActivityFilter } from "../computer/activity/model";
import { useFullCheck } from "../computer/check/full";
import { useSetupIntents } from "../feedback";
import { UpdateNotice } from "../release/update/notice";
import { sidebarWidth } from "../sidebar";
import {
  useCompactWindow,
  useKeptFocus,
  useSidebarPreference,
  useWindowKeys,
} from "./hooks";
import { Rail } from "./rail";
import { Sheets } from "./sheets";
import { Stage } from "./stage";
import { Toolbar } from "./toolbar";

export function Shell() {
  const { snapshot, facade } = useRenderer();
  // Shared by the toolbar, the activity page and the recorded event's sheet.
  const [activityFilter, setActivityFilter] = useState<ActivityFilter>("all");
  const activityHeading = useRef<HTMLHeadingElement>(null);
  // The setup page tells of them; the sidebar's count reads them.
  const [setupInputsChanged, setSetupInputsChanged] = useState(false);
  const retained = useSetupIntents(facade, snapshot);
  const fullCheck = useFullCheck(facade, snapshot);
  const frame = useKeptFocus();
  const compactWindow = useCompactWindow(facade);
  const expanded = snapshot.sidebar === "full" && !compactWindow;
  useSidebarPreference(facade, snapshot.sidebar, snapshot.status);
  useWindowKeys(facade);
  return (
    <div
      ref={frame}
      className="desktop"
      data-theme={snapshot.appearance.theme}
      data-accent={snapshot.appearance.accent}
      data-font={snapshot.appearance.font}
      data-sidebar={expanded ? "full" : "rail"}
      data-window-active={snapshot.window.focused}
      style={
        {
          "--rail-width": `${sidebarWidth(expanded, compactWindow)}px`,
          "--toolbar-height": `${shellGeometry.windowBar}px`,
        } as CSSProperties
      }
    >
      <Toolbar
        snapshot={snapshot}
        facade={facade}
        expanded={expanded}
        compact={compactWindow}
        filter={activityFilter}
        heading={activityHeading}
        fullCheck={fullCheck}
      />
      <Rail
        snapshot={snapshot}
        facade={facade}
        retained={retained}
        inputsChanged={setupInputsChanged}
      />
      <Stage
        snapshot={snapshot}
        facade={facade}
        retained={retained}
        onInputsChanged={setSetupInputsChanged}
        filter={activityFilter}
        onFilter={setActivityFilter}
        heading={activityHeading}
      />
      <UpdateNotice snapshot={snapshot} facade={facade} />
      <Sheets
        snapshot={snapshot}
        facade={facade}
        fullCheck={fullCheck}
        filter={activityFilter}
        onFilter={setActivityFilter}
        heading={activityHeading}
      />
    </div>
  );
}
