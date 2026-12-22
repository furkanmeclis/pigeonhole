import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { HStack, VStack, StackItem } from "@astryxdesign/core/Layout";
import { Card } from "@astryxdesign/core/Card";
import { Heading, Text } from "@astryxdesign/core/Text";
import { Code } from "@astryxdesign/core/Code";
import { Button } from "@astryxdesign/core/Button";
import { Icon } from "@astryxdesign/core/Icon";
import { Badge } from "@astryxdesign/core/Badge";
import { Token } from "@astryxdesign/core/Token";
import { StatusDot } from "@astryxdesign/core/StatusDot";
import { Table, pixel } from "@astryxdesign/core/Table";
import { TextInput } from "@astryxdesign/core/TextInput";
import { MultiSelector } from "@astryxdesign/core/MultiSelector";
import { Switch } from "@astryxdesign/core/Switch";
import { Dialog, DialogHeader } from "@astryxdesign/core/Dialog";
import { AlertDialog } from "@astryxdesign/core/AlertDialog";
import { EmptyState } from "@astryxdesign/core/EmptyState";
import { Spinner } from "@astryxdesign/core/Spinner";
import { useToast } from "@astryxdesign/core/Toast";
import { Plus } from "lucide-react";

import { api, controlInfo, type Agent, type Project } from "../api";
import { subscribe } from "../events";
import { usePrefs } from "../prefs";
import { AgentToken } from "../components/AgentToken";
import { CopyButton } from "../components/common";
import { errorText, formatDateTime } from "../util";

export default function Agents() {
  const { t } = useTranslation();
  const { lang } = usePrefs();
  const toast = useToast();
  const [agents, setAgents] = useState<Agent[] | null>(null);
  const [projects, setProjects] = useState<Project[]>([]);
  const [creating, setCreating] = useState(false);
  const [token, setToken] = useState<{ name: string; token: string } | null>(null);
  const [revoking, setRevoking] = useState<Agent | null>(null);
  const [mcpUrl, setMcpUrl] = useState("");

  const load = useCallback(async () => {
    try {
      const [as, ps] = await Promise.all([api.agents(), api.projects()]);
      setAgents(as);
      setProjects(ps);
    } catch (e) {
      toast({ body: errorText(e, t), type: "error" });
    }
  }, [t, toast]);

  useEffect(() => {
    void load();
    void controlInfo().then((i) => setMcpUrl(`http://127.0.0.1:${i.mcp_port}/mcp`));
    return subscribe((ev) => {
      if (ev.event === "open") void load();
    });
  }, [load]);

  if (!agents) return <Spinner size="lg" />;
  const pname = (id: string) => projects.find((p) => p.id === id)?.name ?? id;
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
          <Button variant="primary" label={t("agents.new")} icon={<Icon icon={Plus} />} onClick={() => setCreating(true)} />
        </HStack>
      </Card>
      <Card padding={0}>
        <Table
          data={sorted}
          idKey="id"
          columns={[
            {
              key: "name",
              header: t("agents.name"),
              renderCell: (a: Agent) => (
                <HStack gap={1.5} vAlign="center">
                  <StatusDot variant={a.revoked_at ? "neutral" : "success"} label={a.revoked_at ? t("agents.revoked") : t("agents.active")} />
                  <Text weight="medium" hasStrikethrough={!!a.revoked_at}>
                    {a.name}
                  </Text>
                </HStack>
              ),
            },
            {
              key: "projects",
              header: t("agents.projects"),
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
              width: pixel(190),
              renderCell: (a: Agent) => <Badge label={a.can_write ? t("agents.readWrite") : t("agents.readOnly")} variant={a.can_write ? "orange" : "neutral"} />,
            },
            {
              key: "created_at",
              header: t("agents.created"),
              width: pixel(160),
              renderCell: (a: Agent) => (
                <Text type="supporting">{a.revoked_at ? t("agents.revokedAt", { when: formatDateTime(a.revoked_at, lang) }) : formatDateTime(a.created_at, lang)}</Text>
              ),
            },
            {
              key: "actions",
              header: "",
              width: pixel(110),
              align: "end",
              renderCell: (a: Agent) => (a.revoked_at ? null : <Button size="sm" variant="ghost" label={t("agents.revoke")} onClick={() => setRevoking(a)} />),
            },
          ]}
          emptyState={
            <EmptyState
              title={t("agents.emptyTitle")}
              description={t("agents.emptyBody")}
              actions={<Button variant="primary" label={t("agents.new")} onClick={() => setCreating(true)} />}
            />
          }
        />
      </Card>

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
      <Dialog isOpen={token !== null} onOpenChange={() => {}} purpose="required" width={780}>
        <VStack gap={3}>
          <DialogHeader title={t("agents.token.title", { name: token?.name ?? "" })} />
          {/* The window can be short: the snippets scroll, the button stays in view. */}
          <VStack isScrollable height="min(560px, calc(100vh - 290px))" aria-label={t("agents.token.label")}>
            {token && <AgentToken token={token.token} />}
          </VStack>
          <HStack hAlign="end">
            <Button variant="primary" label={t("agents.token.done")} onClick={() => setToken(null)} />
          </HStack>
        </VStack>
      </Dialog>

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
  return (
    <Dialog isOpen={isOpen} onOpenChange={onOpenChange} purpose="form" width={500}>
      <VStack gap={4}>
        <DialogHeader title={t("agents.new")} subtitle={t("agents.newHint")} onOpenChange={onOpenChange} />
        <TextInput label={t("agents.name")} description={t("agents.nameHint")} placeholder="claude-code" value={name} onChange={setName} hasAutoFocus />
        <MultiSelector
          label={t("agents.projects")}
          description={t("agents.projectsHint")}
          options={projects.map((p) => ({ value: p.id, label: p.name }))}
          value={pids}
          onChange={setPids}
          triggerDisplay="badges"
          hasSearch
          placeholder={t("agents.pickProjects")}
          emptyText={t("agents.noProjects")}
        />
        <Switch label={t("agents.canWrite")} description={t("agents.canWriteHint")} value={canWrite} onChange={setCanWrite} />
        <HStack gap={2} hAlign="end">
          <Button variant="ghost" label={t("common.cancel")} onClick={() => onOpenChange(false)} />
          <Button
            variant="primary"
            label={t("agents.create")}
            isDisabled={!name.trim() || pids.length === 0}
            clickAction={async () => {
              try {
                const r = await api.createAgent(name.trim(), pids, canWrite);
                setName("");
                setPids([]);
                setCanWrite(false);
                await onCreated(r.agent.name, r.token);
              } catch (e) {
                toast({ body: errorText(e, t), type: "error" });
              }
            }}
          />
        </HStack>
      </VStack>
    </Dialog>
  );
}
