// Pending agent connections: one card per request (main window banner, Agents page, menu-bar
// popover) and the approve dialog. The client name is whatever the client reported: it is only
// ever rendered as text, and the dialog says where it came from.

import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { HStack, VStack } from "@astryxdesign/core/Layout";
import { Text } from "@astryxdesign/core/Text";
import { Code } from "@astryxdesign/core/Code";
import { Banner } from "@astryxdesign/core/Banner";
import { Button } from "@astryxdesign/core/Button";
import { TextInput } from "@astryxdesign/core/TextInput";
import { MultiSelector } from "@astryxdesign/core/MultiSelector";
import { Switch } from "@astryxdesign/core/Switch";
import { Dialog, DialogHeader } from "@astryxdesign/core/Dialog";
import { useToast } from "@astryxdesign/core/Toast";

import { DurationPicker, durationOK, durationToISO, NO_LIMIT, type DurationValue } from "./DurationPicker";
import { api, type ConnectRequest, type Project } from "../api";
import { approveRequest, denyRequest, processText, suggestName } from "../connect";
import { errorText, formatTime } from "../util";
import { usePrefs } from "../prefs";

/** One card per pending request, newest first. Renders nothing when there are none. */
export function ConnectRequestCards({ requests, compact = false }: { requests: ConnectRequest[]; compact?: boolean }) {
  const [reviewing, setReviewing] = useState<string | null>(null);
  const current = requests.find((r) => r.id === reviewing) ?? null;
  // The request may expire or be answered elsewhere (popover vs. window) while the dialog is open.
  useEffect(() => {
    if (reviewing && !current) setReviewing(null);
  }, [reviewing, current]);
  if (requests.length === 0) return null;
  const sorted = [...requests].sort((a, b) => b.created_at.localeCompare(a.created_at));
  return (
    <>
      <VStack gap={2}>
        {sorted.map((r) => (
          <RequestCard key={r.id} request={r} compact={compact} onReview={() => setReviewing(r.id)} />
        ))}
      </VStack>
      <ApproveDialog request={current} onClose={() => setReviewing(null)} width={compact ? 340 : 520} />
    </>
  );
}

function RequestCard({ request: r, compact, onReview }: { request: ConnectRequest; compact: boolean; onReview: () => void }) {
  const { t } = useTranslation();
  const { lang } = usePrefs();
  const toast = useToast();
  return (
    <Banner
      status="info"
      title={t("connect.request.title", { client: r.client_name })}
      description={
        <VStack gap={0.5}>
          <Text type="supporting">
            {r.kind === "device"
              ? t("connect.request.summaryDevice", { when: formatTime(r.expires_at, lang) })
              : t("connect.request.summary", { code: r.code, when: formatTime(r.expires_at, lang) })}
          </Text>
          {!compact && (
            <Text type="supporting" color="secondary">
              {processText(r.process, t)}
            </Text>
          )}
        </VStack>
      }
      collapsible={false}
      endContent={
        <HStack gap={1.5}>
          <Button
            size={compact ? "sm" : "md"}
            variant="ghost"
            label={t("connect.request.deny")}
            clickAction={async () => {
              try {
                await denyRequest(r.id);
              } catch (e) {
                toast({ body: errorText(e, t), type: "error" });
              }
            }}
          />
          <Button size={compact ? "sm" : "md"} variant="primary" label={t("connect.request.review")} onClick={onReview} />
        </HStack>
      }
    />
  );
}

export function ApproveDialog({ request, onClose, width = 520 }: { request: ConnectRequest | null; onClose: () => void; width?: number }) {
  const { t } = useTranslation();
  const toast = useToast();
  const [projects, setProjects] = useState<Project[]>([]);
  const [name, setName] = useState("");
  const [pids, setPids] = useState<string[]>([]);
  const [canWrite, setCanWrite] = useState(false);
  const [limit, setLimit] = useState<DurationValue>(NO_LIMIT);

  const id = request?.id;
  const clientName = request?.client_name ?? "";
  useEffect(() => {
    if (!id) return;
    // Fresh choices for every request: nothing preselected, read only.
    setName(suggestName(clientName));
    setPids([]);
    setCanWrite(false);
    setLimit(NO_LIMIT);
    void api.projects().then((ps) => setProjects(ps.filter((p) => !p.archived)), () => setProjects([]));
  }, [id, clientName]);

  const close = (o: boolean) => !o && onClose();
  return (
    <Dialog isOpen={request !== null} onOpenChange={close} purpose="form" width={width}>
      {request && (
        <VStack gap={4}>
          <DialogHeader title={t("connect.request.dialogTitle")} onOpenChange={close} />
          <VStack gap={1}>
            <Text type="supporting" color="secondary">
              {t("connect.request.reported")}
            </Text>
            <Text weight="semibold">{request.client_name}</Text>
          </VStack>
          <VStack gap={1}>
            <Text type="supporting" color="secondary">
              {t("connect.request.via")}
            </Text>
            <Text>{t(request.kind === "device" ? "connect.request.kind.device" : "connect.request.kind.oauth")}</Text>
          </VStack>
          <VStack gap={1}>
            <Text type="supporting" color="secondary">
              {t("connect.request.requestedBy")}
            </Text>
            {/* Named by the OS from the connection; still only a hint, not a guarantee. */}
            <Text>{processText(request.process, t)}</Text>
            <Text type="supporting" color="secondary">
              {t("connect.request.processHint")}
            </Text>
          </VStack>
          {request.kind !== "device" && (
            <VStack gap={1}>
              <Text type="supporting" color="secondary">
                {t("connect.request.matchCode")}
              </Text>
              <HStack>
                <Code>{request.code}</Code>
              </HStack>
              <Text type="supporting" color="secondary">
                {t("connect.request.matchHint")}
              </Text>
            </VStack>
          )}
          <TextInput label={t("agents.name")} description={t("agents.nameHint")} value={name} onChange={setName} hasAutoFocus />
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
          <DurationPicker value={limit} onChange={setLimit} />
          <HStack gap={2} hAlign="end">
            <Button
              variant="ghost"
              label={t("connect.request.deny")}
              clickAction={async () => {
                try {
                  await denyRequest(request.id);
                  toast({ body: t("connect.request.denied"), type: "info" });
                } catch (e) {
                  toast({ body: errorText(e, t), type: "error" });
                }
                onClose();
              }}
            />
            <Button
              variant="primary"
              label={t("connect.request.approve")}
              isDisabled={!name.trim() || pids.length === 0 || !durationOK(limit)}
              clickAction={async () => {
                try {
                  await approveRequest(request.id, name.trim(), pids, canWrite, durationToISO(limit));
                  toast({ body: t("connect.request.approved", { name: name.trim() }), type: "info" });
                  onClose();
                } catch (e) {
                  toast({ body: errorText(e, t), type: "error" });
                }
              }}
            />
          </HStack>
        </VStack>
      )}
    </Dialog>
  );
}
