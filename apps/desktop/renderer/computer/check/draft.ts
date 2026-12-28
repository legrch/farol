import { useEffect, useRef, useState } from "react";

/** The app name as typed. It follows the saved one until it is edited. */
export function useAppName(selectedName: string) {
  const [appName, setAppName] = useState(selectedName);
  const previousName = useRef(selectedName);
  useEffect(() => {
    if (appName === previousName.current) setAppName(selectedName);
    previousName.current = selectedName;
  }, [appName, selectedName]);
  return [appName, setAppName] as const;
}
