import { BridgeProvider } from "./bridge/context";
import type { AppBridge } from "./bridge/types";
import { AppShell } from "./shell/AppShell";
import { NavigationProvider } from "./shell/navigation";

export default function App({ bridge }: { bridge: AppBridge }) {
  return (
    <BridgeProvider bridge={bridge}>
      <NavigationProvider>
        <AppShell />
      </NavigationProvider>
    </BridgeProvider>
  );
}
