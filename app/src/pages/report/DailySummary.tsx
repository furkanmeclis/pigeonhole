import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { HStack, VStack } from "@astryxdesign/core/Layout";
import { Card } from "@astryxdesign/core/Card";
import { Heading, Text } from "@astryxdesign/core/Text";
import { Switch } from "@astryxdesign/core/Switch";
import { TimeInput, type ISOTimeString } from "@astryxdesign/core/TimeInput";
import { useToast } from "@astryxdesign/core/Toast";

import { api, type ReportNotify } from "../../api";
import { payload, subscribe } from "../../events";
import { errorText } from "../../util";

/** The optional end-of-day summary notification (counts only). Off by default. */
export function DailySummary() {
  const { t } = useTranslation();
  const toast = useToast();
  const [cfg, setCfg] = useState<ReportNotify | null>(null);
  const fail = useCallback((e: unknown) => toast({ body: errorText(e, t), type: "error" }), [t, toast]);

  useEffect(() => {
    const load = () => api.reportNotify().then(setCfg, fail);
    void load();
    return subscribe((ev) => {
      if (ev.event === "open") void load();
      else if (ev.event === "report_notify") {
        const p = payload<ReportNotify>(ev);
        if (p) setCfg(p);
      }
    });
  }, [fail]);

  if (!cfg) return null;
  const save = async (next: ReportNotify) => {
    const prev = cfg;
    setCfg(next);
    try {
      setCfg(await api.putReportNotify(next));
    } catch (e) {
      setCfg(prev);
      fail(e);
    }
  };
  return (
    <Card>
      <VStack gap={3}>
        <VStack gap={1}>
          <Heading level={3}>{t("report.notify.title")}</Heading>
          <Text type="supporting" color="secondary">
            {t("report.notify.hint")}
          </Text>
        </VStack>
        <HStack gap={4} vAlign="center" wrap="wrap">
          <Switch label={t("report.notify.enabled")} value={cfg.enabled} onChange={(on) => void save({ ...cfg, enabled: on })} />
          <TimeInput
            label={t("report.notify.time")}
            size="sm"
            hourFormat="24h"
            isDisabled={!cfg.enabled}
            value={cfg.time as ISOTimeString}
            onChange={(v) => {
              const time = (v ?? "").slice(0, 5);
              if (/^\d\d:\d\d$/.test(time) && time !== cfg.time) void save({ ...cfg, time });
            }}
          />
        </HStack>
      </VStack>
    </Card>
  );
}
