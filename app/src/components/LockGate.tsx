// The lock screen of the main window. While the app is locked (lock.ts) it takes the place of
// the whole app: the background service is stopped, so no page would work anyway.

import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { openUrl } from "@tauri-apps/plugin-opener";
import { Layout, LayoutContent, HStack, VStack } from "@astryxdesign/core/Layout";
import { Card } from "@astryxdesign/core/Card";
import { Heading, Text } from "@astryxdesign/core/Text";
import { Button } from "@astryxdesign/core/Button";
import { Banner } from "@astryxdesign/core/Banner";
import { MetadataList, MetadataListItem } from "@astryxdesign/core/MetadataList";
import { DatabaseZap, ShieldAlert } from "lucide-react";

import { lockView, type LockView } from "../lock";
import { usePrefs } from "../prefs";
import { shell } from "../shell";
import { ToneIcon } from "../ui/ToneIcon";
import { RELEASES_URL, updates, useUpdateState, type UpdateState } from "../updates";
import { UpdateProgress } from "./UpdateProgress";

export function LockGate({ children }: { children: ReactNode }) {
  const { lang } = usePrefs();
  const s = useUpdateState();
  const lock = lockView(s, lang);
  return s && lock ? <LockScreen s={s} lock={lock} /> : <>{children}</>;
}

function LockScreen({ s, lock }: { s: UpdateState; lock: LockView }) {
  const { t } = useTranslation();
  const a = s.available;
  const busy = s.phase !== "idle";
  const required = lock.kind === "required";
  return (
    <Layout
      height="fill"
      content={
        <LayoutContent role="main" padding={4}>
          <div className="ph-lock">
            <Card>
              <VStack gap={4}>
                <HStack vAlign="center" gap={3}>
                  <ToneIcon icon={required ? ShieldAlert : DatabaseZap} tone="warning" size="lg" />
                  <Heading level={1}>{required ? t("lock.requiredTitle") : t("lock.newerTitle")}</Heading>
                </HStack>
                <Text display="block">{required ? t("lock.requiredBody", { version: lock.minimum }) : t("lock.newerBody", { current: s.current })}</Text>
                {required && lock.reason && <Banner status="warning" title={t("lock.reason")} description={lock.reason} collapsible={false} />}
                <MetadataList>
                  <MetadataListItem label={t("updates.installed")}>
                    <Text>{s.current}</Text>
                  </MetadataListItem>
                  {!required && lock.version && (
                    <MetadataListItem label={t("lock.lastUsed")}>
                      <Text>{lock.version}</Text>
                    </MetadataListItem>
                  )}
                  {a && (
                    <MetadataListItem label={t("updates.latest")}>
                      <Text>{a.version}</Text>
                    </MetadataListItem>
                  )}
                </MetadataList>
                {s.error && !busy && <Banner status="error" title={t("lock.errorTitle")} description={t("lock.errorBody")} collapsible={false} />}
                <UpdateProgress s={s} />
                <HStack gap={2} wrap="wrap">
                  {/* Without a found update (offline, or not checked yet) the first step is to look for one. */}
                  {a ? (
                    <Button variant="primary" label={t("lock.update", { version: a.version })} isDisabled={busy} clickAction={() => updates.install().catch(() => {})} />
                  ) : (
                    <Button
                      variant="primary"
                      label={s.checking ? t("updates.checking") : t("updates.check")}
                      isDisabled={busy || s.checking}
                      clickAction={async () => void (await updates.check())}
                    />
                  )}
                  <Button label={t("lock.download")} onClick={() => void openUrl(RELEASES_URL).catch(() => {})} />
                  <Button variant="ghost" label={t("tray.quit")} isDisabled={busy} onClick={() => void shell.quit()} />
                </HStack>
                <Text type="supporting" color="secondary" display="block">
                  {t("lock.hint")}
                </Text>
              </VStack>
            </Card>
          </div>
        </LayoutContent>
      }
    />
  );
}
