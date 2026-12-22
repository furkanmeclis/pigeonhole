import { useTranslation } from "react-i18next";
import { invoke } from "@tauri-apps/api/core";
import { save } from "@tauri-apps/plugin-dialog";
import { writeText } from "@tauri-apps/plugin-clipboard-manager";
import { DropdownMenu } from "@astryxdesign/core/DropdownMenu";
import { Icon } from "@astryxdesign/core/Icon";
import { useToast } from "@astryxdesign/core/Toast";
import { ClipboardCopy, Download, FileJson, FileSpreadsheet } from "lucide-react";

import { exportFileName, exportPathError, withExtension, type ExportFormat } from "../export";
import { errorText } from "../util";

/**
 * "Export" menu: save as CSV or JSON to a file the owner picks in the save dialog (Rust writes
 * exactly that file), or copy CSV to the clipboard. `build` makes the text only after a path
 * was picked, so a long export is not built for nothing.
 */
export function ExportMenu({
  kind,
  isDisabled,
  build,
  copyCSV,
}: {
  kind: "activity" | "report";
  isDisabled?: boolean;
  build: (format: ExportFormat) => Promise<string> | string;
  copyCSV: () => Promise<string> | string;
}) {
  const { t } = useTranslation();
  const toast = useToast();
  const fail = (e: unknown) => toast({ body: errorText(e, t), type: "error" });

  const saveAs = async (format: ExportFormat) => {
    try {
      const picked = await save({
        title: t("export.dialogTitle"),
        defaultPath: exportFileName(kind, format, new Date()),
        filters: [format === "csv" ? { name: "CSV", extensions: ["csv"] } : { name: "JSON", extensions: ["json"] }],
      });
      if (!picked) return;
      const path = withExtension(picked, format);
      if (exportPathError(path)) {
        toast({ body: t("export.badPath"), type: "error" });
        return;
      }
      const content = await build(format);
      await invoke("save_export", { path, content });
      toast({ body: t("export.saved", { name: path.split(/[\\/]/).pop() }), type: "info" });
    } catch (e) {
      fail(e);
    }
  };

  return (
    <DropdownMenu
      button={{ label: t("export.button"), variant: "secondary", icon: <Icon icon={Download} />, isDisabled }}
      alignment="end"
      items={[
        { label: t("export.csv"), description: t("export.csvHint"), icon: <Icon icon={FileSpreadsheet} />, onClick: () => void saveAs("csv") },
        { label: t("export.json"), description: t("export.jsonHint"), icon: <Icon icon={FileJson} />, onClick: () => void saveAs("json") },
        { type: "divider" },
        {
          label: t("export.copyCSV"),
          icon: <Icon icon={ClipboardCopy} />,
          onClick: async () => {
            try {
              await writeText(await copyCSV());
              toast({ body: t("export.copied"), type: "info" });
            } catch (e) {
              fail(e);
            }
          },
        },
      ]}
    />
  );
}
