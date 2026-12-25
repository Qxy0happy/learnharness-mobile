import { useEffect, useRef } from "react";
import { useBridge } from "../bridge/context";
import SessionListPage from "../pages/SessionListPage";
import SettingsPage from "../pages/SettingsPage";
import SessionPage from "../session/SessionPage";
import { FOREGROUND_STOP_EVENT } from "./foregroundStop";
import { useNavigation } from "./navigation";

export function AppShell() {
  const { route } = useNavigation();
  const bridge = useBridge();
  const stoppingRef = useRef(false);

  // The notification Stop listener lives at the application root so it works
  // on every route, including while a backgrounded WebView sits on the list.
  useEffect(() => {
    const unsubscribe = bridge.onForegroundStop(() => {
      if (stoppingRef.current) return;
      stoppingRef.current = true;
      void bridge
        .stopActiveTurn()
        .then(
          () => {
            window.dispatchEvent(new CustomEvent(FOREGROUND_STOP_EVENT));
          },
          (error: unknown) => {
            window.dispatchEvent(new CustomEvent(FOREGROUND_STOP_EVENT, { detail: { error } }));
          },
        )
        .finally(() => {
          stoppingRef.current = false;
        });
    });
    return unsubscribe;
  }, [bridge]);

  return (
    <div className="app-shell min-h-dvh bg-background text-foreground">
      {route.name === "sessions" ? <SessionListPage /> : null}
      {route.name === "settings" ? <SettingsPage /> : null}
      {route.name === "session" ? <SessionPage sessionId={route.sessionId} /> : null}
    </div>
  );
}
