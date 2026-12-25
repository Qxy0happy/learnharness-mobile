import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from "react";

export type Route =
  | { name: "sessions" }
  | { name: "session"; sessionId: string }
  | { name: "settings" };

interface HistoryState {
  route?: Route;
  index?: number;
}

interface NavigationState {
  route: Route;
  index: number;
}

interface NavigationValue extends NavigationState {
  navigate: (route: Route, options?: { replace?: boolean }) => void;
  back: () => void;
}

const NavigationContext = createContext<NavigationValue | null>(null);

function parseRoute(pathname: string): Route {
  if (pathname === "/settings" || pathname === "/settings/") {
    return { name: "settings" };
  }
  const match = /^\/session\/([^/]+)\/?$/.exec(pathname);
  if (match) {
    let sessionId = match[1];
    try {
      sessionId = decodeURIComponent(match[1]);
    } catch {
      // Keep the raw segment when it is not valid percent-encoding.
    }
    return { name: "session", sessionId };
  }
  return { name: "sessions" };
}

function pathFor(route: Route): string {
  switch (route.name) {
    case "sessions":
      return "/";
    case "settings":
      return "/settings";
    case "session":
      return `/session/${encodeURIComponent(route.sessionId)}`;
  }
}

function readState(fallbackRoute: Route, fallbackIndex: number): NavigationState {
  const raw = window.history.state as HistoryState | null;
  const route = raw?.route ?? fallbackRoute ?? parseRoute(window.location.pathname);
  const index = typeof raw?.index === "number" ? raw.index : fallbackIndex;
  return { route, index };
}

export function NavigationProvider({ children }: { children: ReactNode }) {
  const [state, setState] = useState<NavigationState>(() => ({
    route: parseRoute(window.location.pathname),
    index: 0,
  }));

  // Seed the history entry so back() can tell whether an in-app entry exists.
  useEffect(() => {
    const current = window.history.state as HistoryState | null;
    if (typeof current?.index !== "number") {
      const seeded: HistoryState = { route: parseRoute(window.location.pathname), index: 0 };
      window.history.replaceState(seeded, "", window.location.pathname + window.location.search);
    }
  }, []);

  useEffect(() => {
    const onPopState = (event: PopStateEvent) => {
      const raw = event.state as HistoryState | null;
      const route = raw?.route ?? parseRoute(window.location.pathname);
      const index = typeof raw?.index === "number" ? raw.index : 0;
      setState({ route, index });
    };
    window.addEventListener("popstate", onPopState);
    return () => window.removeEventListener("popstate", onPopState);
  }, []);

  const navigate = useCallback((route: Route, options?: { replace?: boolean }) => {
    const current = readState(route, 0);
    const index = options?.replace ? current.index : current.index + 1;
    const next: HistoryState = { route, index };
    const url = pathFor(route);
    if (options?.replace) {
      window.history.replaceState(next, "", url);
    } else {
      window.history.pushState(next, "", url);
    }
    setState({ route, index });
  }, []);

  const back = useCallback(() => {
    const current = readState({ name: "sessions" }, 0);
    if (current.index > 0) {
      window.history.back();
      return;
    }
    const fallback: Route = { name: "sessions" };
    window.history.replaceState({ route: fallback, index: 0 }, "", "/");
    setState({ route: fallback, index: 0 });
  }, []);

  const value = useMemo<NavigationValue>(
    () => ({ ...state, navigate, back }),
    [state, navigate, back],
  );

  return <NavigationContext.Provider value={value}>{children}</NavigationContext.Provider>;
}

export function useNavigation(): NavigationValue {
  const value = useContext(NavigationContext);
  if (!value) {
    throw new Error("useNavigation must be used inside NavigationProvider");
  }
  return value;
}
