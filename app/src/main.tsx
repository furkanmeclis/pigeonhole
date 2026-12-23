import { renderRoot } from "./root";
import App from "./App";
import { LockGate } from "./components/LockGate";
import { installContextMenu } from "./contextMenu";

installContextMenu({ native: true });
renderRoot(
  <LockGate>
    <App />
  </LockGate>,
);
