import { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { HStack, VStack, StackItem } from "@astryxdesign/core/Layout";
import { Card } from "@astryxdesign/core/Card";
import { Heading, Text } from "@astryxdesign/core/Text";
import { Button } from "@astryxdesign/core/Button";
import { IconButton } from "@astryxdesign/core/IconButton";
import { Icon } from "@astryxdesign/core/Icon";
import { Badge } from "@astryxdesign/core/Badge";
import { Token } from "@astryxdesign/core/Token";
import { List, ListItem } from "@astryxdesign/core/List";
import { Table, pixel, proportional } from "@astryxdesign/core/Table";
import { TextInput } from "@astryxdesign/core/TextInput";
import { Switch } from "@astryxdesign/core/Switch";
import { AlertDialog } from "@astryxdesign/core/AlertDialog";
import { EmptyState } from "@astryxdesign/core/EmptyState";
import { Divider } from "@astryxdesign/core/Divider";
import { Spinner } from "@astryxdesign/core/Spinner";
import { useToast } from "@astryxdesign/core/Toast";
import { Archive, ArchiveRestore, FolderKanban, Plus, Trash2, UserPlus, UsersRound } from "lucide-react";

import { api, type Agent, type CheckedContact, type Group, type Member, type Project } from "../api";
import { PageSkeleton } from "../ui/PageSkeleton";
import { subscribe } from "../events";
import { useApp } from "../App";
import { contactId, errorText, isUsernameKeyError, looksLikeUsername } from "../util";
import { ToneIcon } from "../ui/ToneIcon";
import { AppDialog } from "../ui/AppDialog";

export default function Projects() {
  const { t } = useTranslation();
  const toast = useToast();
  const [projects, setProjects] = useState<Project[] | null>(null);
  const [agents, setAgents] = useState<Agent[]>([]);
  const [selected, setSelected] = useState<string | null>(null);
  const [showArchived, setShowArchived] = useState(false);
  const [creating, setCreating] = useState(false);

  const load = useCallback(async () => {
    try {
      const [ps, as] = await Promise.all([api.projects(), api.agents()]);
      setProjects(ps);
      setAgents(as);
      setSelected((s) => (s && ps.some((p) => p.id === s) ? s : (ps.find((p) => !p.archived)?.id ?? ps[0]?.id ?? null)));
    } catch (e) {
      toast({ body: errorText(e, t), type: "error" });
    }
  }, [t, toast]);

  useEffect(() => {
    void load();
    return subscribe((ev) => {
      if (ev.event === "open") void load();
    });
  }, [load]);

  if (!projects) return <PageSkeleton />;

  const visible = projects.filter((p) => showArchived || !p.archived || p.id === selected);
  const project = projects.find((p) => p.id === selected) ?? null;

  return (
    <HStack gap={4} vAlign="start">
      <StackItem>
      <Card width={240} padding={2}>
        <VStack gap={2}>
          <Button variant="primary" label={t("projects.new")} icon={<Icon icon={Plus} />} onClick={() => setCreating(true)} width="100%" />
          {visible.length === 0 ? (
            <EmptyState icon={<ToneIcon icon={FolderKanban} tone="secondary" size="md" />} title={t("projects.emptyTitle")} description={t("projects.emptyBody")} isCompact />
          ) : (
            <List density="balanced">
              {visible.map((p) => (
                <ListItem
                  key={p.id}
                  label={p.name}
                  description={t("projects.memberCount", { count: p.members.length })}
                  startContent={<Icon icon={FolderKanban} size="sm" color={p.archived ? "disabled" : "secondary"} />}
                  endContent={p.archived ? <Badge label={t("projects.archived")} /> : undefined}
                  isSelected={p.id === selected}
                  onClick={() => setSelected(p.id)}
                />
              ))}
            </List>
          )}
          <Divider />
          <Switch size="sm" label={t("projects.showArchived")} value={showArchived} onChange={setShowArchived} />
        </VStack>
      </Card>
      </StackItem>
      <StackItem size="fill">
        {project ? (
          <ProjectDetail key={project.id} project={project} projects={projects} agents={agents} reload={load} />
        ) : (
          <Card>
            <EmptyState
              icon={<ToneIcon icon={FolderKanban} tone="accent" size="lg" />}
              title={t("projects.emptyTitle")}
              description={t("projects.emptyBody")}
              actions={<Button variant="primary" label={t("projects.new")} onClick={() => setCreating(true)} />}
            />
          </Card>
        )}
      </StackItem>
      <CreateProjectDialog
        isOpen={creating}
        onOpenChange={setCreating}
        onCreated={async (p) => {
          await load();
          setSelected(p.id);
        }}
      />
    </HStack>
  );
}

function CreateProjectDialog({ isOpen, onOpenChange, onCreated }: { isOpen: boolean; onOpenChange: (o: boolean) => void; onCreated: (p: Project) => Promise<void> }) {
  const { t } = useTranslation();
  const toast = useToast();
  const [name, setName] = useState("");
  const [notes, setNotes] = useState("");
  const submit = async () => {
    try {
      const p = await api.createProject(name.trim(), notes.trim());
      setName("");
      setNotes("");
      onOpenChange(false);
      await onCreated(p);
    } catch (e) {
      toast({ body: errorText(e, t), type: "error" });
    }
  };
  return (
    <AppDialog
      isOpen={isOpen}
      onOpenChange={onOpenChange}
      width={460}
      title={t("projects.new")}
      subtitle={t("projects.newHint")}
      footer={
        <>
          <Button variant="ghost" label={t("common.cancel")} onClick={() => onOpenChange(false)} />
          <Button variant="primary" label={t("common.create")} isDisabled={!name.trim()} clickAction={submit} />
        </>
      }
    >
      <TextInput label={t("projects.name")} placeholder={t("projects.namePlaceholder")} value={name} onChange={setName} hasAutoFocus onEnter={() => name.trim() && void submit()} />
      <TextInput label={t("projects.notes")} description={t("projects.notesHint")} value={notes} onChange={setNotes} isOptional />
    </AppDialog>
  );
}

function ProjectDetail({ project, projects, agents, reload }: { project: Project; projects: Project[]; agents: Agent[]; reload: () => Promise<void> }) {
  const { t } = useTranslation();
  const toast = useToast();
  const [removing, setRemoving] = useState<Member | null>(null);
  const [groupsOpen, setGroupsOpen] = useState(false);
  const fail = (e: unknown) => toast({ body: errorText(e, t), type: "error" });

  const access = agents.filter((a) => !a.revoked_at && a.project_ids.includes(project.id));
  // A member is orphaned when no other project (archived ones included) lists it: removing it
  // deletes the chat's stored messages and media.
  const orphaned = (m: Member) => !projects.some((p) => p.id !== project.id && p.members.some((x) => x.jid === m.jid));

  return (
    <VStack gap={4}>
      <Card>
        <VStack gap={3}>
          <HStack vAlign="center" gap={2} wrap="wrap">
            <StackItem size="fill">
              <VStack gap={1}>
                <HStack gap={2} vAlign="center">
                  <Heading level={2}>{project.name}</Heading>
                  {project.archived && <Badge label={t("projects.archived")} />}
                </HStack>
                {project.notes && (
                  <Text type="supporting" color="secondary">
                    {project.notes}
                  </Text>
                )}
              </VStack>
            </StackItem>
            <Button
              label={project.archived ? t("projects.unarchive") : t("projects.archive")}
              icon={<Icon icon={project.archived ? ArchiveRestore : Archive} />}
              tooltip={project.archived ? undefined : t("projects.archiveHint")}
              clickAction={async () => {
                try {
                  await (project.archived ? api.unarchiveProject(project.id) : api.archiveProject(project.id));
                  await reload();
                } catch (e) {
                  fail(e);
                }
              }}
            />
          </HStack>
          <HStack gap={1.5} vAlign="center" wrap="wrap">
            <Text type="supporting" color="secondary">
              {t("projects.agentsWithAccess")}
            </Text>
            {access.length === 0 ? (
              <Text type="supporting">{t("projects.noAgents")}</Text>
            ) : (
              access.map((a) => <Token key={a.id} size="sm" label={a.name} />)
            )}
          </HStack>
        </VStack>
      </Card>

      {!project.archived && <AddContact project={project} onAdded={reload} />}

      <Card>
        <VStack gap={3}>
          <HStack vAlign="center" gap={2}>
            <StackItem size="fill">
              <Heading level={3}>{t("projects.members")}</Heading>
            </StackItem>
            {!project.archived && <Button label={t("projects.addGroup")} icon={<Icon icon={UsersRound} />} onClick={() => setGroupsOpen(true)} />}
          </HStack>
          <Table
            data={project.members}
            idKey="jid"
            density="compact"
            columns={[
              {
                key: "display_name",
                header: t("projects.memberName"),
                width: proportional(1, { minWidth: 160 }),
                renderCell: (m: Member) => <Text weight="medium">{m.display_name || t("projects.unnamed")}</Text>,
              },
              {
                key: "pn",
                width: pixel(180),
                header: t("projects.memberId"),
                renderCell: (m: Member) => (
                  <Text type="supporting" hasTabularNumbers maxLines={1}>
                    {m.kind === "contact" ? contactId(m) : m.jid}
                  </Text>
                ),
              },
              {
                key: "kind",
                header: t("projects.memberKind"),
                width: pixel(110),
                renderCell: (m: Member) => <Badge label={t(`projects.kind.${m.kind}`)} variant={m.kind === "group" ? "purple" : "neutral"} />,
              },
              {
                key: "actions",
                header: "",
                width: pixel(56),
                align: "end",
                renderCell: (m: Member) => (
                  <IconButton variant="ghost" size="sm" label={t("projects.removeMember", { name: m.display_name || contactId(m) || m.jid })} icon={<Icon icon={Trash2} />} onClick={() => setRemoving(m)} />
                ),
              },
            ]}
            emptyState={<EmptyState icon={<ToneIcon icon={UsersRound} tone="secondary" size="md" />} title={t("projects.noMembersTitle")} description={t("projects.noMembersBody")} isCompact />}
          />
        </VStack>
      </Card>

      <GroupPicker isOpen={groupsOpen} onOpenChange={setGroupsOpen} project={project} onAdded={reload} />

      <AlertDialog
        isOpen={removing !== null}
        onOpenChange={(o) => !o && setRemoving(null)}
        title={t("projects.removeTitle", { name: removing ? removing.display_name || contactId(removing) : "" })}
        description={removing && orphaned(removing) ? t("projects.removeOrphaned") : t("projects.removeShared")}
        actionLabel={t("common.remove")}
        cancelLabel={t("common.cancel")}
        onAction={async () => {
          if (!removing) return;
          try {
            const r = await api.removeMember(project.id, removing.jid);
            if (r.orphaned_deleted) toast({ body: t("projects.orphanDeleted"), type: "info" });
            await reload();
          } catch (e) {
            fail(e);
          }
          setRemoving(null);
        }}
      />
    </VStack>
  );
}

/** Add a contact by number or username: check it on WhatsApp first, then confirm the name. */
function AddContact({ project, onAdded }: { project: Project; onAdded: () => Promise<void> }) {
  const { t } = useTranslation();
  const toast = useToast();
  const { status } = useApp();
  const [who, setWho] = useState("");
  const [askKey, setAskKey] = useState(false);
  const [key, setKey] = useState("");
  const [checked, setChecked] = useState<CheckedContact | null>(null);
  const [name, setName] = useState("");
  const [error, setError] = useState<string | null>(null);
  const connected = status.state === "connected";

  const check = async () => {
    setError(null);
    setChecked(null);
    try {
      const r = looksLikeUsername(who) ? await api.checkUsername(who.trim(), key.trim()) : await api.checkNumber(who.trim());
      setChecked(r);
      setName(r.name);
    } catch (e) {
      if (isUsernameKeyError(e)) {
        setAskKey(true);
        // The first time, the key field that appears says what is missing.
        if (!key.trim()) return;
      }
      setError(errorText(e, t));
    }
  };
  const already = checked && project.members.some((m) => m.jid === checked.jid);

  return (
    <Card>
      <VStack gap={3}>
        <Heading level={3}>{t("projects.addContact")}</Heading>
        <HStack gap={2} vAlign="end" wrap="wrap">
          <TextInput
            label={t("projects.phone")}
            description={t("projects.phoneHint")}
            placeholder="+90 555 000 00 00"
            width={260}
            value={who}
            onChange={(v) => {
              setWho(v);
              setAskKey(false);
              setKey("");
              setChecked(null);
              setError(null);
            }}
            onEnter={() => who.trim() && connected && void check()}
            isDisabled={!connected}
            disabledMessage={t("errors.notConnected")}
            status={error ? { type: "error", message: error } : checked ? { type: "success", message: checked.name ? t("projects.onWhatsAppAs", { name: checked.name }) : t("projects.onWhatsApp") } : undefined}
          />
          {askKey && (
            <TextInput
              label={t("projects.usernameKey")}
              description={t("projects.usernameKeyHint")}
              width={260}
              value={key}
              onChange={(v) => {
                setKey(v);
                setChecked(null);
                setError(null);
              }}
              onEnter={() => key.trim() && connected && void check()}
              hasAutoFocus
            />
          )}
          <Button label={t("projects.check")} isDisabled={!who.trim() || !connected || (askKey && !key.trim())} clickAction={check} />
        </HStack>
        {checked && (
          <HStack gap={2} vAlign="end" wrap="wrap">
            <TextInput label={t("projects.displayName")} description={t("projects.displayNameHint")} width={260} value={name} onChange={setName} />
            <Button
              variant="primary"
              label={already ? t("projects.alreadyMember") : t("projects.addToProject", { project: project.name })}
              icon={<Icon icon={UserPlus} />}
              isDisabled={!!already}
              clickAction={async () => {
                try {
                  if (checked.username) await api.addContactByUsername(project.id, checked.username, key.trim(), name.trim());
                  else await api.addContact(project.id, checked.pn, name.trim());
                  setWho("");
                  setAskKey(false);
                  setKey("");
                  setChecked(null);
                  setName("");
                  await onAdded();
                } catch (e) {
                  toast({ body: errorText(e, t), type: "error" });
                }
              }}
            />
          </HStack>
        )}
      </VStack>
    </Card>
  );
}

function GroupPicker({ isOpen, onOpenChange, project, onAdded }: { isOpen: boolean; onOpenChange: (o: boolean) => void; project: Project; onAdded: () => Promise<void> }) {
  const { t } = useTranslation();
  const toast = useToast();
  const [groups, setGroups] = useState<Group[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [q, setQ] = useState("");

  useEffect(() => {
    if (!isOpen) return;
    setGroups(null);
    setError(null);
    api
      .groups()
      .then((g) => setGroups(g.sort((a, b) => a.name.localeCompare(b.name))))
      .catch((e) => setError(errorText(e, t)));
  }, [isOpen, t]);

  const shown = useMemo(() => (groups ?? []).filter((g) => g.name.toLowerCase().includes(q.trim().toLowerCase())), [groups, q]);

  return (
    <AppDialog
      isOpen={isOpen}
      onOpenChange={onOpenChange}
      purpose="info"
      width={520}
      gap={3}
      title={t("projects.addGroup")}
      subtitle={t("projects.addGroupHint", { project: project.name })}
      footer={<Button variant="primary" label={t("common.done")} onClick={() => onOpenChange(false)} />}
    >
      <TextInput label={t("common.search")} isLabelHidden placeholder={t("projects.searchGroups")} startIcon="search" value={q} onChange={setQ} hasClear hasAutoFocus />
      {error ? (
        <Text color="secondary">{error}</Text>
      ) : !groups ? (
        <Spinner />
      ) : shown.length === 0 ? (
        <EmptyState icon={<ToneIcon icon={UsersRound} tone="secondary" size="md" />} title={t("projects.noGroups")} isCompact />
      ) : (
        <List hasDividers density="compact">
          {shown.map((g) => {
            const added = project.members.some((m) => m.jid === g.jid);
            return (
              <ListItem
                key={g.jid}
                label={g.name || g.jid}
                description={t("projects.participants", { count: g.participants })}
                endContent={
                  added ? (
                    <Badge label={t("projects.added")} variant="success" />
                  ) : (
                    <Button
                      size="sm"
                      label={t("common.add")}
                      clickAction={async () => {
                        try {
                          await api.addGroup(project.id, g.jid);
                          await onAdded();
                        } catch (e) {
                          toast({ body: errorText(e, t), type: "error" });
                        }
                      }}
                    />
                  )
                }
              />
            );
          })}
        </List>
      )}
    </AppDialog>
  );
}
