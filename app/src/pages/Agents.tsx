import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { HStack, VStack, StackItem } from "@astryxdesign/core/Layout";
import { Card } from "@astryxdesign/core/Card";
import { Heading, Text } from "@astryxdesign/core/Text";
import { Code } from "@astryxdesign/core/Code";
import { Button } from "@astryxdesign/core/Button";
import { Icon } from "@astryxdesign/core/Icon";
import { IconButton } from "@astryxdesign/core/IconButton";
import { Badge } from "@astryxdesign/core/Badge";
import { Token } from "@astryxdesign/core/Token";
import { StatusDot } from "@astryxdesign/core/StatusDot";
import { Table, pixel, proportional } from "@astryxdesign/core/Table";
import { TextInput } from "@astryxdesign/core/TextInput";
import { Switch } from "@astryxdesign/core/Switch";
import { Dialog, DialogHeader } from "@astryxdesign/core/Dialog";
import { AlertDialog } from "@astryxdesign/core/AlertDialog";
import { EmptyState } from "@astryxdesign/core/EmptyState";
import { Collapsible } from "@astryxdesign/core/Collapsible";
import { useToast } from "@astryxdesign/core/Toast";
import { BookOpen, Bot, FolderPen, Plus, KeyRound, SendHorizontal, Timer, TimerOff } from "lucide-react";

import { api, controlInfo, type Agent, type Project, type Report } from "../api";
import { PageSkeleton } from "../ui/PageSkeleton";
import { Sparkline } from "../ui/charts";
import { subscribe } from "../events";
import { usePrefs } from "../prefs";
import { AgentToken } from "../components/AgentToken";
import { ConnectAgent } from "../components/ConnectAgent";
import { ConnectRequestCards } from "../components/ConnectRequests";
import { useConnectRequests } from "../connect";
import { CopyButton } from "../components/common";
import { DurationPicker, durationOK, durationToISO, NO_LIMIT, type DurationValue } from "../components/DurationPicker";
import { expiryStatus, extendByDay, inText } from "../expiry";
import { errorText, formatDateTime } from "../util";
import { ToneIcon } from "../ui/ToneIcon";
import { AppDialog } from "../ui/AppDialog";
import { ProjectPicker } from "../components/ProjectPicker";

export default function Agents() {
  const { t } = useTranslation();
  const { lang } = usePrefs();
  const toast = useToast();
  const [agents, setAgents] = useState<Agent[] | null>(null);
  const [projects, setProjects] = useState<Project[]>([]);
  const [creating, setCreating] = useState(false);
  const [connecting, setConnecting] = useState(false);
  const requests = useConnectRequests();
  const [token, setToken] = useState<{ name: string; token: string } | null>(null);
  const [revoking, setRevoking] = useState<Agent | null>(null);
  const [limiting, setLimiting] = useState<Agent | null>(null);
  const [editing, setEditing] = useState<Agent | null>(null);
  const [mcpUrl, setMcpUrl] = useState("");
  const [now, setNow] = useState(() => new Date());
  const [week, setWeek] = useState<Report | null>(null);

  // "Expires in …" counts down.
  useEffect(() => {
    const id = window.setInterval(() => setNow(new Date()), 30_000);
    return () => window.clearInterval(id);
  }, []);

  const load = useCallback(async () => {
    try {
      const [as, ps] = await Promise.all([api.agents(), api.projects()]);
      setAgents(as);
      setProjects(ps);
    } catch (e) {
      toast({ body: errorText(e, t), type: "error" });
    }
    // The 7-day trend per agent is extra: the list works without it.
    api.report("7d").then(setWeek, () => setWeek(null));
  }, [t, toast]);

  useEffect(() => {
    void load();
    void controlInfo().then((i) => setMcpUrl(`http://127.0.0.1:${i.mcp_port}/mcp`));
    return subscribe((ev) => {
      // New agents arrive by approval too (possibly from the menu-bar popover).
      // "agents": a time limit changed or passed.
      if (ev.event === "open" || ev.event === "connect_requests" || ev.event === "agents") void load();
    });
  }, [load]);

  if (!agents) return <PageSkeleton />;
  const pname = (id: string) => projects.find((p) => p.id === id)?.name ?? id;
  const trend = (name: string) => week?.agents.find((a) => a.name === name);
  const day = (start: string) => new Intl.DateTimeFormat(lang, { weekday: "short", day: "numeric", month: "short" }).format(new Date(start));
  const sorted = [...agents].sort((a, b) => Number(!!a.revoked_at) - Number(!!b.revoked_at) || a.name.localeCompare(b.name));

  return (
    <VStack gap={4}>
      <Card>
        <HStack gap={3} vAlign="center" wrap="wrap">
          <StackItem size="fill">
            <VStack gap={1}>
              <Heading level={3}>{t("agents.endpoint")}</Heading>
              <Text type="supporting" color="secondary">
                {t("agents.endpointHint")}
              </Text>
            </VStack>
          </StackItem>
          {mcpUrl && <Code>{mcpUrl}</Code>}
          {mcpUrl && <CopyButton text={mcpUrl} label={t("common.copy")} />}
          <Button variant="primary" label={t("connect.title")} icon={<Icon icon={Plus} />} onClick={() => setConnecting(true)} />
        </HStack>
      </Card>
      {requests.length > 0 && (
        <VStack gap={2}>
          <Heading level={3}>{t("connect.request.pending")}</Heading>
          <ConnectRequestCards requests={requests} />
        </VStack>
      )}
      <Card padding={0}>
        <Table
          data={sorted}
          idKey="id"
          columns={[
            {
              key: "name",
              header: t("agents.name"),
              width: proportional(1, { minWidth: 180 }),
              renderCell: (a: Agent) => (
                <HStack gap={1.5} vAlign="center">
                  <StatusDot variant={a.revoked_at ? "neutral" : "success"} label={a.revoked_at ? t("agents.revoked") : t("agents.active")} />
                  <VStack gap={0}>
                    <Text weight="medium" hasStrikethrough={!!a.revoked_at}>
                      {a.name}
                    </Text>
                    {/* Reported by the client when it connected: plain text only. */}
                    <Text type="supporting" color="secondary" maxLines={1}>
                      {a.client ? `${a.client} · ${t(`agents.auth.${a.auth ?? "manual"}`)}` : t(`agents.auth.${a.auth ?? "manual"}`)}
                    </Text>
                  </VStack>
                </HStack>
              ),
            },
            {
              key: "projects",
              header: t("agents.projects"),
              width: proportional(1, { minWidth: 140 }),
              renderCell: (a: Agent) => (
                <HStack gap={1} wrap="wrap">
                  {a.project_ids.map((id) => (
                    <Token key={id} size="sm" label={pname(id)} />
                  ))}
                </HStack>
              ),
            },
            {
              key: "access",
              header: t("agents.access"),
              width: pixel(140),
              renderCell: (a: Agent) => (
                <Badge
                  label={a.can_write ? t("agents.readWrite") : t("agents.readOnly")}
                  variant={a.can_write ? "orange" : "neutral"}
                  icon={<Icon icon={a.can_write ? SendHorizontal : BookOpen} size="xsm" />}
                />
              ),
            },
            {
              key: "week",
              header: t("agents.week"),
              width: pixel(116),
              renderCell: (a: Agent) => {
                const r = trend(a.name);
                if (!week) return null;
                const series = r?.series ?? week.buckets.map(() => 0);
                return (
                  <Sparkline
                    width={96}
                    height={24}
                    series={a.revoked_at ? "neutral" : "blue"}
                    label={t("agents.weekLabel", { name: a.name, count: r?.calls ?? 0 })}
                    points={series.map((v, i) => ({ value: v, title: t("report.agents.trendPoint", { when: day(week.buckets[i]?.start ?? ""), count: v }) }))}
                  />
                );
              },
            },
            {
              key: "created_at",
              header: t("agents.created"),
              width: pixel(150),
              renderCell: (a: Agent) => (
                <Text type="supporting">{a.revoked_at ? t("agents.revokedAt", { when: formatDateTime(a.revoked_at, lang) }) : formatDateTime(a.created_at, lang)}</Text>
              ),
            },
            {
              key: "expires_at",
              header: t("agents.expiry.column"),
              width: pixel(160),
              renderCell: (a: Agent) => <ExpiryCell agent={a} now={now} lang={lang} onChange={() => setLimiting(a)} />,
            },
            {
              key: "actions",
              header: "",
              width: pixel(136),
              align: "end",
              renderCell: (a: Agent) =>
                a.revoked_at ? null : (
                  <HStack gap={1} vAlign="center" hAlign="end">
                    <IconButton
                      size="sm"
                      variant="ghost"
                      label={t("agents.editProjects.action", { name: a.name })}
                      icon={<Icon icon={FolderPen} />}
                      onClick={() => setEditing(a)}
                    />
                    <Button size="sm" variant="ghost" label={t("agents.revoke")} onClick={() => setRevoking(a)} />
                  </HStack>
                ),
            },
          ]}
          emptyState={
            <EmptyState
              icon={<ToneIcon icon={Bot} tone="accent" size="lg" />}
              title={t("agents.emptyTitle")}
              description={t("agents.emptyBody")}
              actions={<Button variant="primary" label={t("connect.title")} onClick={() => setConnecting(true)} />}
            />
          }
        />
      </Card>

      <Collapsible defaultIsOpen={false} trigger={<Text weight="medium">{t("connect.advanced")}</Text>}>
        <VStack gap={2} paddingBlockStart={2}>
          <Text type="supporting" color="secondary">
            {t("connect.advancedHint")}
          </Text>
          <HStack>
            <Button variant="secondary" label={t("agents.new")} icon={<Icon icon={KeyRound} />} onClick={() => setCreating(true)} />
          </HStack>
        </VStack>
      </Collapsible>

      <Dialog isOpen={connecting} onOpenChange={setConnecting} purpose="form" width={720}>
        <VStack gap={3}>
          <DialogHeader title={t("connect.title")} onOpenChange={setConnecting} />
          <ConnectAgent />
          <HStack hAlign="end">
            <Button variant="primary" label={t("common.done")} onClick={() => setConnecting(false)} />
          </HStack>
        </VStack>
      </Dialog>

      <CreateAgentDialog
        isOpen={creating}
        onOpenChange={setCreating}
        projects={projects.filter((p) => !p.archived)}
        onCreated={async (name, tok) => {
          setCreating(false);
          setToken({ name, token: tok });
          await load();
        }}
      />

      {/* Shown once: no Escape, backdrop or close button. Only "I saved the token" closes it. */}
      <AppDialog
        isOpen={token !== null}
        onOpenChange={() => {}}
        purpose="required"
        hasClose={false}
        width={780}
        title={t("agents.token.title", { name: token?.name ?? "" })}
        bodyLabel={t("agents.token.label")}
        footer={<Button variant="primary" label={t("agents.token.done")} onClick={() => setToken(null)} />}
      >
        {token && <AgentToken token={token.token} />}
      </AppDialog>

      <TimeLimitDialog agent={limiting} onClose={() => setLimiting(null)} onSaved={load} />

      <EditProjectsDialog agent={editing} projects={projects.filter((p) => !p.archived)} onClose={() => setEditing(null)} onSaved={load} />

      <AlertDialog
        isOpen={revoking !== null}
        onOpenChange={(o) => !o && setRevoking(null)}
        title={t("agents.revokeTitle", { name: revoking?.name ?? "" })}
        description={t("agents.revokeBody")}
        actionLabel={t("agents.revoke")}
        cancelLabel={t("common.cancel")}
        onAction={async () => {
          if (!revoking) return;
          try {
            await api.revokeAgent(revoking.id);
            await load();
          } catch (e) {
            toast({ body: errorText(e, t), type: "error" });
          }
          setRevoking(null);
        }}
      />
    </VStack>
  );
}

function CreateAgentDialog({
  isOpen,
  onOpenChange,
  projects,
  onCreated,
}: {
  isOpen: boolean;
  onOpenChange: (o: boolean) => void;
  projects: Project[];
  onCreated: (name: string, token: string) => Promise<void>;
}) {
  const { t } = useTranslation();
  const toast = useToast();
  const [name, setName] = useState("");
  const [pids, setPids] = useState<string[]>([]);
  const [canWrite, setCanWrite] = useState(false);
  const [limit, setLimit] = useState<DurationValue>(NO_LIMIT);
  return (
    <AppDialog
      isOpen={isOpen}
      onOpenChange={onOpenChange}
      width={500}
      title={t("agents.new")}
      subtitle={t("agents.newHint")}
      footer={
        <>
          <Button variant="ghost" label={t("common.cancel")} onClick={() => onOpenChange(false)} />
          <Button
            variant="primary"
            label={t("agents.create")}
            isDisabled={!name.trim() || pids.length === 0 || !durationOK(limit)}
            clickAction={async () => {
              try {
                const r = await api.createAgent(name.trim(), pids, canWrite, durationToISO(limit));
                setName("");
                setPids([]);
                setCanWrite(false);
                setLimit(NO_LIMIT);
                await onCreated(r.agent.name, r.token);
              } catch (e) {
                toast({ body: errorText(e, t), type: "error" });
              }
            }}
          />
        </>
      }
    >
      <TextInput label={t("agents.name")} description={t("agents.nameHint")} placeholder="claude-code" value={name} onChange={setName} hasAutoFocus />
      <ProjectPicker projects={projects} value={pids} onChange={setPids} />
      <Switch label={t("agents.canWrite")} description={t("agents.canWriteHint")} value={canWrite} onChange={setCanWrite} />
      <DurationPicker value={limit} onChange={setLimit} />
    </AppDialog>
  );
}

function ExpiryCell({ agent, now, lang, onChange }: { agent: Agent; now: Date; lang: string; onChange: () => void }) {
  const { t } = useTranslation();
  const st = expiryStatus(agent.expires_at, agent.revoked_at, now);
  if (agent.revoked_at) {
    return st.kind === "expired" ? <Badge label={t("agents.expiry.expired")} variant="neutral" icon={<Icon icon={TimerOff} size="xsm" />} /> : null;
  }
  return (
    <HStack gap={1} vAlign="center">
      <StackItem size="fill">
        {st.kind === "left" ? (
          <VStack gap={0}>
            <Text type="supporting">{t("agents.expiry.in", { when: inText(st, lang) })}</Text>
            {agent.expires_at && (
              <Text type="supporting" color="secondary">
                {formatDateTime(agent.expires_at, lang)}
              </Text>
            )}
          </VStack>
        ) : st.kind === "expired" ? (
          <Badge label={t("agents.expiry.expired")} variant="neutral" icon={<Icon icon={TimerOff} size="xsm" />} />
        ) : (
          <Text type="supporting" color="secondary">
            {t("agents.expiry.none")}
          </Text>
        )}
      </StackItem>
      <IconButton size="sm" variant="ghost" label={t("agents.expiry.change", { name: agent.name })} icon={<Icon icon={Timer} />} onClick={onChange} />
    </HStack>
  );
}

/** Extend, shorten or remove an active agent's time limit. */
function TimeLimitDialog({ agent, onClose, onSaved }: { agent: Agent | null; onClose: () => void; onSaved: () => Promise<void> }) {
  const { t } = useTranslation();
  const { lang } = usePrefs();
  const toast = useToast();
  const [limit, setLimit] = useState<DurationValue>(NO_LIMIT);
  const id = agent?.id;
  useEffect(() => {
    if (id) setLimit(NO_LIMIT);
  }, [id]);

  const save = async (at: string | null) => {
    if (!agent) return;
    try {
      await api.setAgentExpiry(agent.id, at);
      toast({ body: at ? t("agents.expiry.saved", { when: formatDateTime(at, lang) }) : t("agents.expiry.removed"), type: "info" });
      await onSaved();
      onClose();
    } catch (e) {
      toast({ body: errorText(e, t), type: "error" });
    }
  };
  const close = (o: boolean) => !o && onClose();
  return (
    <AppDialog
      isOpen={agent !== null}
      onOpenChange={close}
      width={460}
      title={agent ? t("agents.expiry.title", { name: agent.name }) : ""}
      footer={
        agent && (
          <>
            {agent.expires_at && (
              <Button
                size="sm"
                variant="secondary"
                label={t("agents.expiry.plusDay")}
                icon={<Icon icon={Plus} />}
                clickAction={() => save(extendByDay(agent.expires_at as string, new Date()).toISOString())}
              />
            )}
            {agent.expires_at && (
              <Button size="sm" variant="secondary" label={t("agents.expiry.remove")} icon={<Icon icon={TimerOff} />} clickAction={() => save(null)} />
            )}
            <StackItem size="fill">{null}</StackItem>
            <Button variant="ghost" label={t("common.cancel")} onClick={onClose} />
            <Button
              variant="primary"
              label={t("common.save")}
              isDisabled={!durationOK(limit) || (limit.duration === "none" && !agent.expires_at)}
              clickAction={() => save(durationToISO(limit))}
            />
          </>
        )
      }
    >
      {agent && (
        <>
          <Text type="supporting" color="secondary">
            {agent.expires_at ? t("agents.expiry.current", { when: formatDateTime(agent.expires_at, lang) }) : t("agents.expiry.currentNone")}
          </Text>
          <DurationPicker value={limit} onChange={setLimit} label={t("agents.expiry.newLabel")} />
        </>
      )}
    </AppDialog>
  );
}

/** Change which projects an active agent may use. Applies to its next call. */
function EditProjectsDialog({
  agent,
  projects,
  onClose,
  onSaved,
}: {
  agent: Agent | null;
  projects: Project[];
  onClose: () => void;
  onSaved: () => Promise<void>;
}) {
  const { t } = useTranslation();
  const toast = useToast();
  const [pids, setPids] = useState<string[]>([]);
  const id = agent?.id;
  const current = agent?.project_ids;
  useEffect(() => {
    // Start from what the agent has now; archived projects drop out of the picker.
    if (id) setPids((current ?? []).filter((p) => projects.some((x) => x.id === p)));
  }, [id, current, projects]);
  const close = (o: boolean) => !o && onClose();
  const unchanged = !!agent && sameSet(pids, agent.project_ids);
  return (
    <AppDialog
      isOpen={agent !== null}
      onOpenChange={close}
      width={500}
      title={agent ? t("agents.editProjects.title", { name: agent.name }) : ""}
      subtitle={t("agents.editProjects.hint")}
      footer={
        <>
          <Button variant="ghost" label={t("common.cancel")} onClick={onClose} />
          <Button
            variant="primary"
            label={t("common.save")}
            isDisabled={!agent || pids.length === 0 || unchanged}
            clickAction={async () => {
              if (!agent) return;
              try {
                await api.setAgentProjects(agent.id, pids);
                toast({ body: t("agents.editProjects.saved", { name: agent.name }), type: "info" });
                await onSaved();
                onClose();
              } catch (e) {
                toast({ body: errorText(e, t), type: "error" });
              }
            }}
          />
        </>
      }
    >
      <ProjectPicker projects={projects} value={pids} onChange={setPids} />
      {pids.length === 0 && (
        <Text type="supporting" color="secondary">
          {t("agents.editProjects.needOne")}
        </Text>
      )}
    </AppDialog>
  );
}

function sameSet(a: string[], b: string[]): boolean {
  return a.length === b.length && a.every((x) => b.includes(x));
}
