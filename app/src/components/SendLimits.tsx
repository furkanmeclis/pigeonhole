import { useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Card } from "@astryxdesign/core/Card";
import { HStack, VStack, StackItem } from "@astryxdesign/core/Layout";
import { Heading, Text } from "@astryxdesign/core/Text";
import { Skeleton } from "@astryxdesign/core/Skeleton";
import { Gauge } from "lucide-react";

import { api, type Agent, type LimitsUsage, type Project } from "../api";
import { subscribe } from "../events";
import { UsageBar } from "../ui/charts";
import { ToneIcon } from "../ui/ToneIcon";

const POLL_MS = 5000;

/** How full each send window is right now (the same four windows as the menu-bar popover). */
export function SendLimits() {
  const { t } = useTranslation();
  const [usage, setUsage] = useState<LimitsUsage | null>(null);
  const [agents, setAgents] = useState<Agent[]>([]);
  const [projects, setProjects] = useState<Project[]>([]);

  useEffect(() => {
    let live = true;
    const load = () =>
      api.limitsUsage().then(
        (u) => live && setUsage(u),
        () => {},
      );
    void load();
    void Promise.all([api.agents(), api.projects()]).then(
      ([as, ps]) => {
        if (!live) return;
        setAgents(as);
        setProjects(ps);
      },
      () => {},
    );
    const h = window.setInterval(load, POLL_MS);
    const un = subscribe((ev) => {
      if (ev.event === "open" || ev.event === "audit") void load();
    });
    return () => {
      live = false;
      window.clearInterval(h);
      un();
    };
  }, []);

  const names = useMemo(() => {
    const m = new Map<string, string>();
    for (const a of agents) m.set(a.id, a.name);
    for (const p of projects) for (const x of p.members) if (x.display_name) m.set(x.jid, x.display_name);
    return m;
  }, [agents, projects]);

  return (
    <Card>
      <VStack gap={3}>
        <HStack gap={2} vAlign="center">
          <ToneIcon icon={Gauge} tone="accent" />
          <StackItem size="fill">
            <VStack gap={0}>
              <Heading level={3}>{t("connection.limitsTitle")}</Heading>
              <Text type="supporting" color="secondary">
                {t("connection.limitsHint")}
              </Text>
            </VStack>
          </StackItem>
        </HStack>
        {usage ? (
          <div className="ph-usage-grid">
            <UsageBar label={t("tray.limitAgentMinute")} who={usage.agent_minute.key && names.get(usage.agent_minute.key)} w={usage.agent_minute} />
            <UsageBar label={t("tray.limitAgentHour")} who={usage.agent_hour.key && names.get(usage.agent_hour.key)} w={usage.agent_hour} />
            <UsageBar label={t("tray.limitChat")} who={usage.chat_hour.key && names.get(usage.chat_hour.key)} w={usage.chat_hour} />
            <UsageBar label={t("tray.limitAccount")} w={usage.account_day} />
          </div>
        ) : (
          <div className="ph-usage-grid" aria-busy>
            {[0, 1, 2, 3].map((i) => (
              <Skeleton key={i} index={i} height={30} />
            ))}
          </div>
        )}
      </VStack>
    </Card>
  );
}
