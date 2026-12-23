import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { HStack, VStack, StackItem } from "@astryxdesign/core/Layout";
import { Card } from "@astryxdesign/core/Card";
import { Text } from "@astryxdesign/core/Text";
import { Button } from "@astryxdesign/core/Button";
import { Badge } from "@astryxdesign/core/Badge";
import { Tooltip } from "@astryxdesign/core/Tooltip";
import { Table, pixel, proportional } from "@astryxdesign/core/Table";
import { Selector } from "@astryxdesign/core/Selector";
import { EmptyState } from "@astryxdesign/core/EmptyState";
import { StatusDot } from "@astryxdesign/core/StatusDot";
import { Token } from "@astryxdesign/core/Token";
import { useToast } from "@astryxdesign/core/Toast";

import { takeAuditPrefilter } from "../auditFilter";
import { api, USER_ACTOR, type Agent, type AuditEntry, type Project } from "../api";
import { payload, subscribe } from "../events";
import { usePrefs } from "../prefs";
import { errorText, formatTime } from "../util";
import { ACTIONS, isTranscriptAction, resultVariant } from "./Audit.actions";
import { ExportMenu } from "../components/ExportMenu";
import { Icon } from "@astryxdesign/core/Icon";
import { ScrollText } from "lucide-react";
import { actionIcon, resultIcon } from "../ui/icons";
import { ToneIcon } from "../ui/ToneIcon";
import { PageSkeleton } from "../ui/PageSkeleton";
import { auditCSV, auditJSON } from "../export";

const PAGE = 100;
const EXPORT_PAGE = 500;
/** An export stops here; the audit log keeps 90 days by default. */
const EXPORT_MAX = 50_000;
const ALL = "__all";

export default function Audit() {
  const { t, i18n } = useTranslation();
  const { lang } = usePrefs();
  const toast = useToast();
  const [rows, setRows] = useState<AuditEntry[] | null>(null);
  const [initial] = useState(takeAuditPrefilter);
  const [actor, setActor] = useState(initial.actor || ALL);
  const [action, setAction] = useState(initial.action || ALL);
  const [target, setTarget] = useState(initial.target ?? "");
  const [more, setMore] = useState(false);
  const [agents, setAgents] = useState<Agent[]>([]);
  const [projects, setProjects] = useState<Project[]>([]);
  const filter = useRef({ actor, action, target });
  filter.current = { actor, action, target };

  const load = useCallback(async () => {
    try {
      const f = { actor: actor === ALL ? "" : actor, action: action === ALL ? "" : action, target, limit: PAGE };
      const [rs, as, ps] = await Promise.all([api.audit(f), api.agents(), api.projects()]);
      setRows(rs);
      setMore(rs.length === PAGE);
      setAgents(as);
      setProjects(ps);
    } catch (e) {
      toast({ body: errorText(e, t), type: "error" });
    }
  }, [actor, action, target, t, toast]);

  useEffect(() => {
    void load();
    return subscribe((ev) => {
      if (ev.event === "open") void load();
      if (ev.event !== "audit") return;
      const e = payload<AuditEntry>(ev);
      if (!e) return;
      const f = filter.current;
      if ((f.actor !== ALL && e.actor !== f.actor) || (f.action !== ALL && e.action !== f.action) || (f.target && e.target !== f.target)) return;
      setRows((rs) => (rs && !rs.some((r) => r.id === e.id) ? [e, ...rs] : rs));
    });
  }, [load]);

  const loadOlder = async () => {
    if (!rows?.length) return;
    try {
      const rs = await api.audit({
        actor: actor === ALL ? "" : actor,
        action: action === ALL ? "" : action,
        target,
        before: rows[rows.length - 1].ts,
        limit: PAGE,
      });
      setRows([...rows, ...rs.filter((r) => !rows.some((x) => x.id === r.id))]);
      setMore(rs.length === PAGE);
    } catch (e) {
      toast({ body: errorText(e, t), type: "error" });
    }
  };

  // Readable targets: member JIDs, agent and project ids become names.
  const names = useMemo(() => {
    const m = new Map<string, string>();
    for (const p of projects) {
      m.set(p.id, p.name);
      for (const x of p.members) if (x.display_name) m.set(x.jid, x.display_name);
    }
    for (const a of agents) m.set(a.id, a.name);
    return m;
  }, [projects, agents]);

  const resultLabel = (r: string) => (i18n.exists(`audit.results.${r}`) ? t(`audit.results.${r}`) : r);
  const labels = { actor: (a: string) => actorLabel(a), action: (a: string) => actionLabel(a), result: resultLabel, target: (x: string) => names.get(x) ?? x };
  const current = { actor: actor === ALL ? "" : actor, action: action === ALL ? "" : action, target };
  // Everything that matches the current filter, newest first, page by page.
  const allRows = async () => {
    const out: AuditEntry[] = [];
    const seen = new Set<number>();
    let before: string | undefined;
    while (out.length < EXPORT_MAX) {
      const rs = await api.audit({ ...current, before, limit: EXPORT_PAGE });
      const fresh = rs.filter((r) => !seen.has(r.id));
      for (const r of fresh) seen.add(r.id);
      out.push(...fresh);
      if (rs.length < EXPORT_PAGE || fresh.length === 0) break;
      before = rs[rs.length - 1].ts;
    }
    return out.slice(0, EXPORT_MAX);
  };

  const actorLabel = (a: string) => (a === USER_ACTOR ? t("audit.you") : a === "anonymous" ? t("audit.anonymous") : a);
  const actionLabel = (a: string) => (i18n.exists(`audit.actions.${a}`) ? t(`audit.actions.${a}`) : a);

  const actorOptions = [
    { value: ALL, label: t("audit.allActors") },
    { value: USER_ACTOR, label: t("audit.you") },
    ...agents.map((a) => ({ value: a.name, label: a.name })),
  ];
  const actionOptions = [{ value: ALL, label: t("audit.allActions") }, ...ACTIONS.map((a) => ({ value: a, label: actionLabel(a) }))];

  return (
    <VStack gap={3}>
      <HStack gap={2} vAlign="end" wrap="wrap">
        <Selector label={t("audit.actor")} options={actorOptions} value={actor} onChange={(v) => setActor(v ?? ALL)} width={220} hasSearch />
        <Selector label={t("audit.action")} options={actionOptions} value={action} onChange={(v) => setAction(v ?? ALL)} width={240} hasSearch />
        {target && <Token label={t("audit.targetFilter", { target: names.get(target) ?? target })} onRemove={() => setTarget("")} />}
        <StackItem size="fill">{null}</StackItem>
        <HStack gap={1.5} vAlign="center">
          <StatusDot variant="success" label={t("audit.live")} isPulsing />
          <Text type="supporting" color="secondary">
            {t("audit.live")}
          </Text>
        </HStack>
        <ExportMenu
          kind="activity"
          isDisabled={!rows?.length}
          build={async (f) => {
            const rs = await allRows();
            return f === "csv" ? auditCSV(rs, labels) : auditJSON(rs, labels, current, new Date());
          }}
          copyCSV={async () => auditCSV(await allRows(), labels).replace(/^\uFEFF/, "")}
        />
      </HStack>
      <Card padding={0}>
        <Table
          data={rows ?? []}
          idKey="id"
          density="compact"
          verticalAlign="top"
          columns={[
            {
              key: "ts",
              header: t("audit.time"),
              width: pixel(84),
              renderCell: (e: AuditEntry) => (
                <Text type="supporting" hasTabularNumbers>
                  {formatTime(e.ts, lang)}
                </Text>
              ),
            },
            { key: "actor", header: t("audit.actor"), width: pixel(120), renderCell: (e: AuditEntry) => <Text weight="medium">{actorLabel(e.actor)}</Text> },
            {
              key: "action",
              header: t("audit.action"),
              // Keeps a readable floor; a narrow window scrolls the table sideways inside its card.
              width: proportional(1, { minWidth: 240 }),
              // Agent-provided text (hello client/purpose) is rendered as plain text, never HTML.
              renderCell: (e: AuditEntry) => (
                <HStack gap={2} vAlign="start">
                  <ToneIcon icon={actionIcon(e.action).icon} tone={actionIcon(e.action).tone} />
                  <VStack gap={0.5}>
                    <HStack gap={1.5} vAlign="center">
                      <Text>{actionLabel(e.action)}</Text>
                      {isTranscriptAction(e.action) && <Badge label={t("audit.transcriptBadge")} variant="info" />}
                    </HStack>
                    {e.detail && (
                      <Text type="supporting" color="secondary" wordBreak="break-word">
                        {e.detail}
                      </Text>
                    )}
                  </VStack>
                </HStack>
              ),
            },
            {
              key: "target",
              header: t("audit.target"),
              width: pixel(170),
              renderCell: (e: AuditEntry) => (
                <Text type="supporting" wordBreak="break-all">
                  {names.get(e.target) ?? e.target}
                </Text>
              ),
            },
            {
              key: "result",
              header: t("audit.result"),
              width: pixel(170),
              renderCell: (e: AuditEntry) =>
                e.result === "attempt" ? (
                  <Tooltip content={t("audit.attemptHint")}>
                    <VStack gap={0.5} hAlign="start">
                      <Badge label={t("audit.results.attempt")} variant="info" icon={<Icon icon={resultIcon("attempt").icon} size="xsm" />} />
                      <Text type="supporting" color="secondary">
                        {t("audit.notSent")}
                      </Text>
                    </VStack>
                  </Tooltip>
                ) : (
                  <Badge label={resultLabel(e.result)} variant={resultVariant(e.result)} icon={<Icon icon={resultIcon(e.result).icon} size="xsm" />} />
                ),
            },
          ]}
          emptyState={
            rows ? (
              <EmptyState icon={<ToneIcon icon={ScrollText} tone="secondary" size="lg" />} title={t("audit.emptyTitle")} description={t("audit.emptyBody")} />
            ) : (
              <PageSkeleton rows={6} />
            )
          }
        />
      </Card>
      {more && (
        <HStack hAlign="center">
          <Button label={t("audit.older")} clickAction={loadOlder} />
        </HStack>
      )}
    </VStack>
  );
}
