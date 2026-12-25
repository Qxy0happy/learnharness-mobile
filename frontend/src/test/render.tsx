import { render } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import App from "../App";
import type { AppBridge } from "../bridge/types";

export function renderApp(bridge: AppBridge, options: { path?: string } = {}) {
  window.history.replaceState(null, "", options.path ?? "/");
  const user = userEvent.setup();
  const result = render(<App bridge={bridge} />);
  return { user, ...result };
}
