import { useTranslation } from "react-i18next";
import { ProgressBar } from "@astryxdesign/core/ProgressBar";
import { Text } from "@astryxdesign/core/Text";

import type { UpdateState } from "../updates";

function formatBytes(n: number): string {
  return n >= 1048576 ? `${(n / 1048576).toFixed(1)} MB` : `${Math.max(1, Math.round(n / 1024))} KB`;
}

/** The download and install steps of a running update; nothing while idle. */
export function UpdateProgress({ s }: { s: UpdateState }) {
  const { t } = useTranslation();
  if (s.phase === "downloading")
    return (
      <ProgressBar
        label={t("updates.downloading")}
        value={s.downloaded}
        max={s.total || Math.max(s.downloaded, 1)}
        hasValueLabel={!!s.total}
        formatValueLabel={(v, max) => `${formatBytes(v)} / ${formatBytes(max)}`}
      />
    );
  if (s.phase === "installing") return <Text weight="medium">{t("updates.installing")}</Text>;
  return null;
}
