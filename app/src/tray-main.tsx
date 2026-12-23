import { renderRoot } from "./root";
import TrayPanel from "./tray/TrayPanel";
import { installContextMenu } from "./contextMenu";

// The popover has no text fields and no menu permission: right-click only loses the browser menu.
installContextMenu({ native: false });
renderRoot(<TrayPanel />);
