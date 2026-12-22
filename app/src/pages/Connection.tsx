import { useCallback, useState } from "react";
import { useTranslation } from "react-i18next";
import { HStack, VStack } from "@astryxdesign/core/Layout";
import { Card } from "@astryxdesign/core/Card";
import { Heading, Text } from "@astryxdesign/core/Text";
import { Button } from "@astryxdesign/core/Button";
import { AlertDialog } from "@astryxdesign/core/AlertDialog";
import { MetadataList, MetadataListItem } from "@astryxdesign/core/MetadataList";
import { useToast } from "@astryxdesign/core/Toast";

import { api } from "../api";
import { useApp } from "../App";
import { usePrefs } from "../prefs";
import { ConnectionDot, QrPanel } from "../components/common";
import { SendLimits } from "../components/SendLimits";
import { STATE_ICONS } from "../ui/icons";
import { ToneIcon } from "../ui/ToneIcon";
import { errorText, formatDateTime } from "../util";

export default function Connection() {
  const { t } = useTranslation();
  const { lang } = usePrefs();
  const toast = useToast();
  const { status, refreshStatus } = useApp();
  const [confirmLogout, setConfirmLogout] = useState(false);
  const onConnected = useCallback(() => void refreshStatus(), [refreshStatus]);
  const linked = status.state === "connected";
  const needsQr = status.state === "waiting_qr";
  const offline = status.state === "disconnected" || status.state === "logged_out";

  return (
    <VStack gap={4}>
      <Card>
        <VStack gap={3}>
          <HStack vAlign="center" gap={2} wrap="wrap">
            <ToneIcon icon={STATE_ICONS[status.state ?? "unknown"].icon} tone={STATE_ICONS[status.state ?? "unknown"].tone} size="md" />
            <Heading level={2}>{t("connection.whatsapp")}</Heading>
            <ConnectionDot state={status.state} />
          </HStack>
          <MetadataList>
            <MetadataListItem label={t("connection.phone")}>
              <Text>{status.phone || t("common.none")}</Text>
            </MetadataListItem>
            <MetadataListItem label={t("connection.since")}>
              <Text>{status.connected_since ? formatDateTime(status.connected_since, lang) : t("common.none")}</Text>
            </MetadataListItem>
            <MetadataListItem label={t("connection.held")}>
              <Text>{t("connection.heldValue", { count: status.held })}</Text>
            </MetadataListItem>
            <MetadataListItem label={t("connection.version")}>
              <Text>{status.version}</Text>
            </MetadataListItem>
          </MetadataList>
          <Text type="supporting" color="secondary" display="block">
            {t("connection.heldHint")}
          </Text>
          <HStack gap={2}>
            {offline && (
              <Button
                variant="primary"
                label={t("connection.connect")}
                clickAction={async () => {
                  try {
                    await api.connect();
                    await refreshStatus();
                  } catch (e) {
                    toast({ body: errorText(e, t), type: "error" });
                  }
                }}
              />
            )}
            {(linked || status.state === "connecting") && (
              <Button variant="destructive" label={t("connection.logout")} onClick={() => setConfirmLogout(true)} />
            )}
          </HStack>
        </VStack>
      </Card>
      {needsQr && (
        <Card>
          <QrPanel onConnected={onConnected} />
        </Card>
      )}
      {linked && <SendLimits />}
      <AlertDialog
        isOpen={confirmLogout}
        onOpenChange={setConfirmLogout}
        title={t("connection.logoutTitle")}
        description={t("connection.logoutBody")}
        actionLabel={t("connection.logout")}
        cancelLabel={t("common.cancel")}
        onAction={async () => {
          try {
            await api.logout();
            await refreshStatus();
          } catch (e) {
            toast({ body: errorText(e, t), type: "error" });
          }
          setConfirmLogout(false);
        }}
      />
    </VStack>
  );
}
