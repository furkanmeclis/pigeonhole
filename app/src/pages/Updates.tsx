// Updates: the installed version, the latest release with its notes, and install on the
// owner's approval. The shell checks for updates at start and every 6 hours (updater.rs).

import { useState } from "react";
import { useTranslation } from "react-i18next";
import { openUrl } from "@tauri-apps/plugin-opener";
import { HStack, VStack } from "@astryxdesign/core/Layout";
import { Card } from "@astryxdesign/core/Card";
import { Heading, Text } from "@astryxdesign/core/Text";
import { Button } from "@astryxdesign/core/Button";
import { Banner } from "@astryxdesign/core/Banner";
import { AlertDialog } from "@astryxdesign/core/AlertDialog";
import { MetadataList, MetadataListItem } from "@astryxdesign/core/MetadataList";
import { CircleCheck, Download } from "lucide-react";

import { usePrefs } from "../prefs";
import { formatDateTime } from "../util";
import { PageSkeleton } from "../ui/PageSkeleton";
import { ToneIcon } from "../ui/ToneIcon";
import { UpdateProgress } from "../components/UpdateProgress";
import { RELEASES_URL, noteLines, updates, useUpdateState } from "../updates";

export default function Updates() {
  const { t } = useTranslation();
  const { lang } = usePrefs();
  const s = useUpdateState();
  const [confirm, setConfirm] = useState(false);

  if (!s) return <PageSkeleton rows={3} />;

  const when = (secs: number | null) => (secs ? formatDateTime(new Date(secs * 1000).toISOString(), lang) : t("common.none"));
  const a = s.available;
  const busy = s.phase !== "idle";

  return (
    <VStack gap={4}>
      {s.error && !busy && <Banner status="warning" title={t("updates.errorTitle")} description={t("updates.errorBody")} collapsible={false} />}

      <Card>
        <VStack gap={3}>
          <HStack vAlign="center" gap={2} wrap="wrap">
            <ToneIcon icon={a ? Download : CircleCheck} tone={a ? "accent" : "success"} size="md" />
            <Heading level={2}>{a ? t("updates.availableTitle", { version: a.version }) : t("updates.upToDate")}</Heading>
          </HStack>
          <MetadataList>
            <MetadataListItem label={t("updates.installed")}>
              <Text>{s.current}</Text>
            </MetadataListItem>
            {a && (
              <MetadataListItem label={t("updates.latest")}>
                <Text>
                  {a.version}
                  {a.date ? ` · ${when(a.date)}` : ""}
                </Text>
              </MetadataListItem>
            )}
            <MetadataListItem label={t("updates.lastChecked")}>
              <Text>{s.checking ? t("updates.checking") : when(s.last_checked)}</Text>
            </MetadataListItem>
          </MetadataList>

          {a && (
            <VStack gap={2}>
              <Heading level={3}>{t("updates.whatsNew")}</Heading>
              {noteLines(a.notes).length > 0 ? (
                <ul className="ph-update-notes">
                  {noteLines(a.notes).map((l, i) => (
                    <li key={i}>
                      <Text>{l}</Text>
                    </li>
                  ))}
                </ul>
              ) : (
                <Text color="secondary">{t("updates.noNotes")}</Text>
              )}
            </VStack>
          )}

          {a?.one_way && (
            <Banner status="warning" title={t("updates.oneWayTitle", { current: s.current })} description={t("updates.oneWayBody", { current: s.current })} collapsible={false} />
          )}

          <UpdateProgress s={s} />

          <HStack gap={2} wrap="wrap">
            {a && <Button variant="primary" label={t("updates.install", { version: a.version })} isDisabled={busy} onClick={() => setConfirm(true)} />}
            <Button label={t("updates.check")} isDisabled={busy || s.checking} clickAction={async () => void (await updates.check())} />
            <Button variant="ghost" label={t("updates.allReleases")} onClick={() => void openUrl(RELEASES_URL).catch(() => {})} />
          </HStack>
          <Text type="supporting" color="secondary" display="block">
            {t("updates.hint")}
          </Text>
        </VStack>
      </Card>

      {a && (
        <AlertDialog
          isOpen={confirm}
          onOpenChange={setConfirm}
          title={t("updates.confirmTitle", { version: a.version })}
          description={a.one_way ? `${t("updates.confirmBody")} ${t("updates.oneWayConfirm", { current: s.current })}` : t("updates.confirmBody")}
          actionLabel={t("updates.confirmAction")}
          cancelLabel={t("common.cancel")}
          onAction={async () => {
            setConfirm(false);
            await updates.install().catch(() => {});
          }}
        />
      )}
    </VStack>
  );
}
