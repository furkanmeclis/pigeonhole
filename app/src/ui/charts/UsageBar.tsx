import { useTranslation } from "react-i18next";
import { HStack, StackItem } from "@astryxdesign/core/Layout";
import { Text } from "@astryxdesign/core/Text";
import { Tooltip } from "@astryxdesign/core/Tooltip";

import type { LimitWindow } from "../../api";
import { quotaLevel, quotaShare } from "../../tray/quota";

/**
 * One send window (agent per minute, chat per hour, …): label and "used / limit" on one line and
 * a thin bar under it, mint while there is room, amber from 80 %, coral at the cap. The busiest
 * agent or chat is named in a tooltip.
 */
export function UsageBar({ label, who, w }: { label: string; who?: string | false; w: LimitWindow }) {
  const { t } = useTranslation();
  const value = t("tray.usedOf", { used: w.used, limit: w.limit });
  const cell = (
    <div className="ph-usage" data-level={quotaLevel(w)}>
      <HStack gap={1} vAlign="center">
        <StackItem size="fill">
          <Text type="supporting" color="secondary" maxLines={1}>
            {label}
          </Text>
        </StackItem>
        <span className="ph-nowrap">
          <Text type="supporting" weight="medium" hasTabularNumbers>
            {value}
          </Text>
        </span>
      </HStack>
      <div className="ph-usage-track" role="progressbar" aria-label={label} aria-valuemin={0} aria-valuemax={w.limit} aria-valuenow={w.used} aria-valuetext={value}>
        <div className="ph-usage-fill" style={{ width: `${quotaShare(w) * 100}%` }} />
      </div>
    </div>
  );
  return who ? <Tooltip content={t("tray.limitWho", { label, name: who })}>{cell}</Tooltip> : cell;
}
