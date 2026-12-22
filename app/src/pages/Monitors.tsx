import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { VStack } from "@astryxdesign/core/Layout";
import { Card } from "@astryxdesign/core/Card";
import { Text } from "@astryxdesign/core/Text";
import { Table, pixel, proportional } from "@astryxdesign/core/Table";
import { EmptyState } from "@astryxdesign/core/EmptyState";
import { useToast } from "@astryxdesign/core/Toast";

import { api, type Agent, type MonitorInfo, type Project } from "../api";
import { subscribe } from "../events";
import { usePrefs } from "../prefs";
import { errorText, formatTime } from "../util";
import { Radar } from "lucide-react";
import { ToneIcon } from "../ui/ToneIcon";

export default function Monitors() {
  const { t } = useTranslation();
  const { lang } = usePrefs();
  const toast = useToast();
  const [mons, setMons] = useState<MonitorInfo[] | null>(null);
  const [agents, setAgents] = useState<Agent[]>([]);
  const [projects, setProjects] = useState<Project[]>([]);

  const load = useCallback(async () => {
    try {
      const [ms, as, ps] = await Promise.all([api.monitors(), api.agents(), api.projects()]);
      setMons(ms);
      setAgents(as);
      setProjects(ps);
    } catch (e) {
      toast({ body: errorText(e, t), type: "error" });
    }
  }, [t, toast]);

  useEffect(() => {
    void load();
    const h = setInterval(() => void load(), 5000); // last-active times move without events
    const unsub = subscribe((ev) => {
      if (ev.event === "monitors" || ev.event === "open") void load();
    });
    return () => {
      clearInterval(h);
      unsub();
    };
  }, [load]);

  const agent = (id: string) => agents.find((a) => a.id === id)?.name ?? id;
  const project = (id: string) => projects.find((p) => p.id === id)?.name ?? id;

  return (
    <VStack gap={3}>
      <Text type="supporting" color="secondary" display="block">
        {t("monitors.lead")}
      </Text>
      <Card padding={0}>
        <Table
          data={mons ?? []}
          idKey="id"
          columns={[
            { key: "agent_id", header: t("monitors.agent"), width: proportional(1, { minWidth: 140 }), renderCell: (m: MonitorInfo) => <Text weight="medium">{agent(m.agent_id)}</Text> },
            { key: "project_id", header: t("monitors.project"), width: proportional(1, { minWidth: 140 }), renderCell: (m: MonitorInfo) => <Text>{project(m.project_id)}</Text> },
            { key: "opened_at", header: t("monitors.opened"), width: proportional(1, { minWidth: 130 }), renderCell: (m: MonitorInfo) => <Text type="supporting">{formatTime(m.opened_at, lang)}</Text> },
            { key: "last_active", header: t("monitors.lastActive"), width: proportional(1, { minWidth: 130 }), renderCell: (m: MonitorInfo) => <Text type="supporting">{formatTime(m.last_active, lang)}</Text> },
            { key: "buffered", header: t("monitors.buffered"), align: "end", width: pixel(120), renderCell: (m: MonitorInfo) => <Text hasTabularNumbers>{m.buffered}</Text> },
          ]}
          emptyState={<EmptyState icon={<ToneIcon icon={Radar} tone="secondary" size="lg" />} title={t("monitors.emptyTitle")} description={t("monitors.emptyBody")} isCompact />}
        />
      </Card>
    </VStack>
  );
}
