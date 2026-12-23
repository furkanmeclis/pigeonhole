import { renderRoot } from "./root";
import App from "./App";
import { installContextMenu } from "./contextMenu";

installContextMenu({ native: true });
renderRoot(<App />);
