import { useTranslation } from "react-i18next";
import { VStack } from "@astryxdesign/core/Layout";
import { Selector } from "@astryxdesign/core/Selector";
import { DateTimeInput, type ISODateTimeString } from "@astryxdesign/core/DateTimeInput";
import { Clock } from "lucide-react";

import { DURATIONS, expiryFor, expiryProblem, localInput, type Duration } from "../expiry";

export type DurationValue = { duration: Duration; custom: string };

export const NO_LIMIT: DurationValue = { duration: "none", custom: "" };

/** How long an agent's access lasts: a few presets, a custom date and time, or no limit. */
export function DurationPicker({ value, onChange, label }: { value: DurationValue; onChange: (v: DurationValue) => void; label?: string }) {
  const { t } = useTranslation();
  const now = new Date();
  const problem = expiryProblem(value.duration, now, value.custom);
  return (
    <VStack gap={2}>
      <Selector
        label={label ?? t("agents.expiry.label")}
        description={t("agents.expiry.hint")}
        startIcon={Clock}
        options={DURATIONS.map((d) => ({ value: d, label: t(`agents.expiry.choice.${d}`) }))}
        value={value.duration}
        onChange={(v) => {
          const duration = (v ?? "none") as Duration;
          // A custom limit starts one day ahead, on the hour.
          const start = new Date(now.getFullYear(), now.getMonth(), now.getDate() + 1, now.getHours() + 1);
          onChange({ duration, custom: duration === "custom" && !value.custom ? localInput(start) : value.custom });
        }}
      />
      {value.duration === "custom" && (
        <DateTimeInput
          label={t("agents.expiry.until")}
          hourFormat="24h"
          value={(value.custom || undefined) as ISODateTimeString | undefined}
          min={localInput(now) as ISODateTimeString}
          onChange={(v) => onChange({ ...value, custom: v ? String(v).slice(0, 16) : "" })}
          status={problem ? { type: "error", message: t(`agents.expiry.problem.${problem}`) } : undefined}
        />
      )}
    </VStack>
  );
}

/** The limit to send to the sidecar: RFC 3339 or null for none. */
export function durationToISO(v: DurationValue, now: Date = new Date()): string | null {
  return expiryFor(v.duration, now, v.custom)?.toISOString() ?? null;
}

/** Whether the choice can be sent (a custom time in the future, within a year). */
export function durationOK(v: DurationValue): boolean {
  return expiryProblem(v.duration, new Date(), v.custom) === "";
}
