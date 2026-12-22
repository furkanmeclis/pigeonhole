import { useCallback, useEffect, useMemo, useRef, useState, type ComponentType } from "react";
import { useTranslation } from "react-i18next";
import { HStack, VStack, StackItem } from "@astryxdesign/core/Layout";
import { Card } from "@astryxdesign/core/Card";
import { Heading, Text } from "@astryxdesign/core/Text";
import { Button } from "@astryxdesign/core/Button";
import { IconButton } from "@astryxdesign/core/IconButton";
import { Icon } from "@astryxdesign/core/Icon";
import { SegmentedControl, SegmentedControlItem } from "@astryxdesign/core/SegmentedControl";
import { DateRangeInput } from "@astryxdesign/core/DateRangeInput";
import type { DateRange, ISODateString } from "@astryxdesign/core/Calendar";
import { Table, pixel, proportional } from "@astryxdesign/core/Table";
import { EmptyState } from "@astryxdesign/core/EmptyState";
import { Spinner } from "@astryxdesign/core/Spinner";
import { useToast } from "@astryxdesign/core/Toast";
import {
  ArrowRight,
  BellRing,
  BookOpen,
  Bot,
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
import { api, type Project, type Report as ReportData, type ReportAgent, type ReportBucket, type ReportChat, type ReportRangeName } from "../api";
import { PageSkeleton } from "../ui/PageSkeleton";
import { BarChart, Sparkline, StackedBar, type Series } from "../ui/charts";
import { ToneIcon } from "../ui/ToneIcon";
import type { Tone } from "../ui/icons";
import { subscribe } from "../events";
import { usePrefs } from "../prefs";
import { errorText, formatDateTime } from "../util";
import { DailySummary } from "./report/DailySummary";
import { ExportMenu } from "../components/ExportMenu";
import { reportCSVFile, reportJSON } from "../export";
import { bucketLabel, isoDay, METRICS, reportCSV, type Metric } from "./report/logic";
import { MessagesSquare } from "lucide-react";

type SummaryCard = { key: string; icon: ComponentType; tone: Tone; value: number; spark?: Metric; filter?: AuditPrefilter };

/** Each chart metric's color: the same in the bar chart, the sparklines and the mix bar. */
export const METRIC_SERIES: Record<Metric, Series> = { read: "blue", sent: "teal", reactions: "purple", alerts: "orange", denied: "red" };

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

  if (!rep) return <PageSkeleton cards={9} rows={3} />;
  const tot = rep.totals;
  const cards: SummaryCard[] = [
    { key: "agents", icon: Bot, tone: "accent", value: tot.agents },
    { key: "read", icon: BookOpen, tone: "accent", value: tot.read, spark: "read" },
    { key: "sent", icon: SendHorizontal, tone: "success", value: tot.sent, spark: "sent", filter: { action: "send_message" } },
    { key: "reactions", icon: SmilePlus, tone: "accent", value: tot.reactions, spark: "reactions", filter: { action: "send_reaction" } },
    { key: "alerts", icon: BellRing, tone: "warning", value: tot.alerts, spark: "alerts", filter: { action: "keyword.alert" } },
    { key: "denied", icon: ShieldX, tone: "error", value: tot.denied, spark: "denied" },
    { key: "quiet", icon: MoonStar, tone: "warning", value: tot.quiet_refused + tot.queued, filter: { action: "queue.add" } },
    { key: "transcriptions", icon: Mic, tone: "secondary", value: tot.transcriptions, filter: { action: "transcribe.run" } },
    { key: "masked", icon: EyeOff, tone: "secondary", value: tot.masked },
  ];
  const when = (start: string) => {
    if (rep.bucket === "hour") return `${bucketLabel({ start } as ReportBucket, "hour", lang)}:00`;
    return new Intl.DateTimeFormat(lang, { weekday: "short", day: "numeric", month: "short" }).format(new Date(start));
  };
  const bars = rep.buckets.map((b) => ({
    label: bucketLabel(b, rep.bucket, lang),
    value: b[metric],
    title: t("report.chart.barTitle", { when: when(b.start), count: b[metric], metric: t(`report.metric.${metric}`) }),
  }));
  const spark = (m: Metric) =>
    rep.buckets.map((b) => ({ value: b[m], title: t("report.chart.barTitle", { when: when(b.start), count: b[m], metric: t(`report.metric.${m}`) }) }));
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
        <ExportMenu
          kind="report"
          isDisabled={empty}
          build={(f) => (f === "csv" ? reportCSVFile(rep, chatName) : reportJSON(rep, chatName, new Date()))}
          copyCSV={() => reportCSV(rep, chatName)}
        />
      </HStack>

      <div className="ph-report-cards">
        {cards.map((c) => (
          <Card key={c.key} padding={3}>
            <VStack gap={1.5}>
              <HStack gap={2} vAlign="center">
                <ToneIcon icon={c.icon} tone={c.tone} />
                <Text type="supporting" color="secondary">
                  {t(`report.card.${c.key}`)}
                </Text>
              </HStack>
              <HStack gap={2} vAlign="end">
                <StackItem size="fill">
                  <Text size="2xl" weight="semibold" hasTabularNumbers>
                    {c.value.toLocaleString(lang)}
                  </Text>
                </StackItem>
                {c.spark && c.value > 0 && (
                  <Sparkline
                    points={spark(c.spark)}
                    series={METRIC_SERIES[c.spark]}
                    width={80}
                    height={28}
                    label={t("report.sparkLabel", { metric: t(`report.metric.${c.spark}`) })}
                  />
                )}
              </HStack>
              {c.key === "quiet" && (
                <Text type="supporting" color="secondary">
                  {t("report.card.quietSplit", { refused: tot.quiet_refused, queued: tot.queued })}
                </Text>
              )}
              {c.filter && c.value > 0 && (
                <HStack>
                  <Button size="sm" variant="ghost" label={t("report.showActivity")} icon={<Icon icon={ArrowRight} />} onClick={() => activity(c.filter ?? {})} />
                </HStack>
              )}
            </VStack>
          </Card>
        ))}
      </div>

      {empty ? (
        <Card>
          <EmptyState icon={<ToneIcon icon={Inbox} tone="secondary" size="lg" />} title={t("report.emptyTitle")} description={t("report.emptyBody")} />
        </Card>
      ) : (
        <>
          <Card>
            <VStack gap={2}>
              <Heading level={3}>{t("report.mix.title")}</Heading>
              <StackedBar
                label={t("report.mix.title")}
                format={(n) => n.toLocaleString(lang)}
                segments={METRICS.map((m) => ({ key: m, label: t(`report.metric.${m}`), value: tot[m], series: METRIC_SERIES[m] }))}
              />
            </VStack>
          </Card>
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
              <BarChart bars={bars} series={METRIC_SERIES[metric]} label={t("report.chart.label", { metric: t(`report.metric.${metric}`) })} />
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
                  { key: "name", header: t("report.agents.name"), width: proportional(1, { minWidth: 140 }), renderCell: (a: ReportAgent) => <Text weight="medium">{a.name}</Text> },
                  {
                    key: "trend",
                    header: t("report.agents.trend"),
                    width: pixel(104),
                    renderCell: (a: ReportAgent) =>
                      a.series?.length > 1 ? (
                        <Sparkline
                          width={90}
                          height={22}
                          label={t("report.agents.trendLabel", { name: a.name })}
                          points={a.series.map((v, i) => ({ value: v, title: t("report.agents.trendPoint", { when: when(rep.buckets[i]?.start ?? ""), count: v }) }))}
                        />
                      ) : null,
                  },
                  ...num<ReportAgent>(["calls", "read", "sent", "reactions", "denied", "masked"], t),
                  { key: "last", header: t("report.last"), width: pixel(150), renderCell: (a: ReportAgent) => <Text type="supporting">{formatDateTime(a.last, lang)}</Text> },
                  {
                    key: "open",
                    header: "",
                    width: pixel(56),
                    align: "end",
                    renderCell: (a: ReportAgent) => (
                      <IconButton size="sm" variant="ghost" label={t("report.showActivity")} icon={<Icon icon={ArrowRight} />} onClick={() => activity({ actor: a.name })} />
                    ),
                  },
                ]}
                emptyState={<EmptyState icon={<ToneIcon icon={Bot} tone="secondary" size="md" />} title={t("report.agents.empty")} isCompact />}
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
                  { key: "chat", header: t("report.chats.chat"), width: proportional(1, { minWidth: 160 }), renderCell: (c: ReportChat) => <Text weight="medium">{chatName(c.chat)}</Text> },
                  ...num<ReportChat>(["read", "sent", "reactions", "alerts", "calls"], t),
                  { key: "last", header: t("report.last"), width: pixel(150), renderCell: (c: ReportChat) => <Text type="supporting">{formatDateTime(c.last, lang)}</Text> },
                  {
                    key: "open",
                    header: "",
                    width: pixel(56),
                    align: "end",
                    renderCell: (c: ReportChat) => (
                      <IconButton size="sm" variant="ghost" label={t("report.showActivity")} icon={<Icon icon={ArrowRight} />} onClick={() => activity({ target: c.chat })} />
                    ),
                  },
                ]}
                emptyState={<EmptyState icon={<ToneIcon icon={MessagesSquare} tone="secondary" size="md" />} title={t("report.chats.empty")} isCompact />}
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
    width: pixel(80),
    align: "end" as const,
    renderCell: (row: T) => <Text hasTabularNumbers>{String(row[k])}</Text>,
  }));
}
