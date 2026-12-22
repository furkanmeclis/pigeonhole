import { useCallback, useEffect, useMemo, useRef, useState, type ComponentType } from "react";
import { useTranslation } from "react-i18next";
import { HStack, VStack, StackItem } from "@astryxdesign/core/Layout";
import { Card } from "@astryxdesign/core/Card";
import { Heading, Text } from "@astryxdesign/core/Text";
import { Button } from "@astryxdesign/core/Button";
import { Icon } from "@astryxdesign/core/Icon";
import { SegmentedControl, SegmentedControlItem } from "@astryxdesign/core/SegmentedControl";
import { DateRangeInput } from "@astryxdesign/core/DateRangeInput";
import type { DateRange, ISODateString } from "@astryxdesign/core/Calendar";
import { Table, pixel } from "@astryxdesign/core/Table";
import { EmptyState } from "@astryxdesign/core/EmptyState";
import { Spinner } from "@astryxdesign/core/Spinner";
import { useToast } from "@astryxdesign/core/Toast";
import { writeText } from "@tauri-apps/plugin-clipboard-manager";
import {
  BellRing,
  BookOpen,
  Bot,
  ClipboardCopy,
  EyeOff,
  Inbox,
  Mic,
  MoonStar,
  SendHorizontal,
  ShieldX,
  SmilePlus,
} from "lucide-react";

import { useApp } from "../App";
import { setAuditPrefilter, type AuditPrefilter } from "../auditFilter";
import { api, type Project, type Report as ReportData, type ReportAgent, type ReportChat, type ReportRangeName } from "../api";
import { BarChart } from "../components/BarChart";
import { subscribe } from "../events";
import { usePrefs } from "../prefs";
import { errorText, formatDateTime } from "../util";
import { DailySummary } from "./report/DailySummary";
import { bucketLabel, isoDay, METRICS, reportCSV, type Metric } from "./report/logic";

type SummaryCard = { key: string; icon: ComponentType; value: number; filter?: AuditPrefilter };

/** Activity report: counts from the activity log only (never content), per period, agent and chat. */
export default function Report() {
  const { t } = useTranslation();
  const { lang } = usePrefs();
  const { go } = useApp();
  const toast = useToast();
  const [range, setRange] = useState<ReportRangeName>("today");
  const [custom, setCustom] = useState<{ start: string; end: string }>(() => {
    const d = new Date();
    return { start: isoDay(new Date(d.getFullYear(), d.getMonth(), d.getDate() - 13)), end: isoDay(d) };
  });
  const [rep, setRep] = useState<ReportData | null>(null);
  const [projects, setProjects] = useState<Project[]>([]);
  const [metric, setMetric] = useState<Metric>("read");
  const [busy, setBusy] = useState(false);
  const timer = useRef<number | undefined>(undefined);

  const load = useCallback(async () => {
    setBusy(true);
    try {
      const [r, ps] = await Promise.all([api.report(range, custom.start, custom.end), api.projects()]);
      setRep(r);
      setProjects(ps);
    } catch (e) {
      toast({ body: errorText(e, t), type: "error" });
    } finally {
      setBusy(false);
    }
  }, [range, custom, t, toast]);

  useEffect(() => {
    void load();
    return subscribe((ev) => {
      if (ev.event === "open") void load();
      // New activity: refresh at most every few seconds.
      if (ev.event === "audit" && timer.current === undefined) {
        timer.current = window.setTimeout(() => {
          timer.current = undefined;
          void load();
        }, 5000);
      }
    });
  }, [load]);
  useEffect(() => () => window.clearTimeout(timer.current), []);

  const names = useMemo(() => {
    const m = new Map<string, string>();
    for (const p of projects) for (const x of p.members) if (x.display_name) m.set(x.jid, x.display_name);
    return m;
  }, [projects]);
  const chatName = useCallback((jid: string) => names.get(jid) ?? jid.split("@")[0], [names]);

  const activity = (f: AuditPrefilter) => {
    setAuditPrefilter(f);
    go("audit");
  };

  if (!rep) return <Spinner size="lg" />;
  const tot = rep.totals;
  const cards: SummaryCard[] = [
    { key: "agents", icon: Bot, value: tot.agents },
    { key: "read", icon: BookOpen, value: tot.read },
    { key: "sent", icon: SendHorizontal, value: tot.sent, filter: { action: "send_message" } },
    { key: "reactions", icon: SmilePlus, value: tot.reactions, filter: { action: "send_reaction" } },
    { key: "alerts", icon: BellRing, value: tot.alerts, filter: { action: "keyword.alert" } },
    { key: "denied", icon: ShieldX, value: tot.denied },
    { key: "quiet", icon: MoonStar, value: tot.quiet_refused + tot.queued, filter: { action: "queue.add" } },
    { key: "transcriptions", icon: Mic, value: tot.transcriptions, filter: { action: "transcribe.run" } },
    { key: "masked", icon: EyeOff, value: tot.masked },
  ];
  const bars = rep.buckets.map((b) => {
    const label = bucketLabel(b, rep.bucket, lang);
    const when = rep.bucket === "hour" ? `${label}:00` : new Intl.DateTimeFormat(lang, { dateStyle: "medium" }).format(new Date(b.start));
    return { label, value: b[metric], title: t("report.chart.barTitle", { when, count: b[metric], metric: t(`report.metric.${metric}`) }) };
  });
  const empty = tot.calls === 0 && tot.alerts === 0 && tot.transcriptions === 0;

  return (
    <VStack gap={4}>
      <HStack gap={2} vAlign="end" wrap="wrap">
        <SegmentedControl label={t("report.range.label")} value={range} onChange={(v) => setRange(v as ReportRangeName)}>
          {(["today", "yesterday", "7d", "custom"] as ReportRangeName[]).map((r) => (
            <SegmentedControlItem key={r} value={r} label={t(`report.range.${r}`)} />
          ))}
        </SegmentedControl>
        {range === "custom" && (
          <DateRangeInput
            label={t("report.range.custom")}
            isLabelHidden
            value={custom as DateRange}
            max={isoDay(new Date()) as ISODateString}
            onChange={(v) => {
              if (v?.start && v?.end) setCustom({ start: v.start, end: v.end });
            }}
          />
        )}
        <StackItem size="fill">{null}</StackItem>
        {busy && <Spinner size="sm" />}
        <Button
          variant="secondary"
          label={t("report.copyCSV")}
          icon={<Icon icon={ClipboardCopy} />}
          isDisabled={empty}
          clickAction={async () => {
            try {
              await writeText(reportCSV(rep, chatName));
              toast({ body: t("report.copied"), type: "info" });
            } catch (e) {
              toast({ body: errorText(e, t), type: "error" });
            }
          }}
        />
      </HStack>

      <div className="ph-report-cards">
        {cards.map((c) => (
          <Card key={c.key} padding={3}>
            <VStack gap={1}>
              <HStack gap={1.5} vAlign="center">
                <Icon icon={c.icon} size="sm" />
                <Text type="supporting" color="secondary">
                  {t(`report.card.${c.key}`)}
                </Text>
              </HStack>
              <Text size="2xl" weight="semibold" hasTabularNumbers>
                {c.value.toLocaleString(lang)}
              </Text>
              {c.key === "quiet" && (
                <Text type="supporting" color="secondary">
                  {t("report.card.quietSplit", { refused: tot.quiet_refused, queued: tot.queued })}
                </Text>
              )}
              {c.filter && c.value > 0 && <Button size="sm" variant="ghost" label={t("report.showActivity")} onClick={() => activity(c.filter ?? {})} />}
            </VStack>
          </Card>
        ))}
      </div>

      {empty ? (
        <Card>
          <EmptyState icon={<Icon icon={Inbox} />} title={t("report.emptyTitle")} description={t("report.emptyBody")} />
        </Card>
      ) : (
        <>
          <Card>
            <VStack gap={3}>
              <HStack gap={2} vAlign="center" wrap="wrap">
                <StackItem size="fill">
                  <Heading level={3}>{t(rep.bucket === "hour" ? "report.chart.hourly" : "report.chart.daily")}</Heading>
                </StackItem>
                <SegmentedControl label={t("report.chart.metric")} size="sm" value={metric} onChange={(v) => setMetric(v as Metric)}>
                  {METRICS.map((m) => (
                    <SegmentedControlItem key={m} value={m} label={t(`report.metric.${m}`)} />
                  ))}
                </SegmentedControl>
              </HStack>
              <BarChart bars={bars} metric={metric} label={t("report.chart.label", { metric: t(`report.metric.${metric}`) })} />
            </VStack>
          </Card>

          <Card padding={0}>
            <VStack gap={0}>
              <HStack paddingInline={3} paddingBlock={2}>
                <Heading level={3}>{t("report.agents.title")}</Heading>
              </HStack>
              <Table
                data={rep.agents}
                idKey="name"
                density="compact"
                columns={[
                  { key: "name", header: t("report.agents.name"), renderCell: (a: ReportAgent) => <Text weight="medium">{a.name}</Text> },
                  ...num<ReportAgent>(["calls", "read", "sent", "reactions", "denied", "masked"], t),
                  { key: "last", header: t("report.last"), width: pixel(150), renderCell: (a: ReportAgent) => <Text type="supporting">{formatDateTime(a.last, lang)}</Text> },
                  {
                    key: "open",
                    header: "",
                    width: pixel(130),
                    align: "end",
                    renderCell: (a: ReportAgent) => <Button size="sm" variant="ghost" label={t("report.showActivity")} onClick={() => activity({ actor: a.name })} />,
                  },
                ]}
                emptyState={<EmptyState title={t("report.agents.empty")} isCompact />}
              />
            </VStack>
          </Card>

          <Card padding={0}>
            <VStack gap={0}>
              <HStack paddingInline={3} paddingBlock={2}>
                <Heading level={3}>{t("report.chats.title")}</Heading>
              </HStack>
              <Table
                data={rep.chats}
                idKey="chat"
                density="compact"
                columns={[
                  { key: "chat", header: t("report.chats.chat"), renderCell: (c: ReportChat) => <Text weight="medium">{chatName(c.chat)}</Text> },
                  ...num<ReportChat>(["read", "sent", "reactions", "alerts", "calls"], t),
                  { key: "last", header: t("report.last"), width: pixel(150), renderCell: (c: ReportChat) => <Text type="supporting">{formatDateTime(c.last, lang)}</Text> },
                  {
                    key: "open",
                    header: "",
                    width: pixel(130),
                    align: "end",
                    renderCell: (c: ReportChat) => <Button size="sm" variant="ghost" label={t("report.showActivity")} onClick={() => activity({ target: c.chat })} />,
                  },
                ]}
                emptyState={<EmptyState title={t("report.chats.empty")} isCompact />}
              />
            </VStack>
          </Card>
        </>
      )}
      <DailySummary />
      <HStack gap={1.5} vAlign="center">
        <Icon icon={EyeOff} size="sm" />
        <Text type="supporting" color="secondary">
          {t("report.privacy")}
        </Text>
      </HStack>
    </VStack>
  );
}

/** Right-aligned number columns. */
function num<T extends object>(keys: (keyof T & string)[], t: (k: string) => string) {
  return keys.map((k) => ({
    key: k,
    header: t(`report.col.${k}`),
    width: pixel(90),
    align: "end" as const,
    renderCell: (row: T) => <Text hasTabularNumbers>{String(row[k])}</Text>,
  }));
}
