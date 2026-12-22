import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Switch } from "@astryxdesign/core/Switch";
import { Banner } from "@astryxdesign/core/Banner";
import { useToast } from "@astryxdesign/core/Toast";

import { api, type Settings } from "../../api";
import { shell, type NotificationPermission } from "../../shell";
import { errorText } from "../../util";
import { Group } from "./Group";
import { permissionNote } from "./logic";

/**
 * Settings → Notifications: system notifications (connection requests, keyword alerts, the
 * end-of-day summary) are opt-in. Turning them on asks the system for permission (macOS) and
 * shows whether notifications are allowed.
 */
export function NotificationsGroup({ value, onSaved }: { value: boolean; onSaved: (s: Settings) => void }) {
  const { t } = useTranslation();
  const toast = useToast();
  const [perm, setPerm] = useState<NotificationPermission | null>(null);
  const [busy, setBusy] = useState(false);
  const fail = useCallback((e: unknown) => toast({ body: errorText(e, t), type: "error" }), [t, toast]);

  // Asked even while off (no prompt without `request`): a build that cannot post notifications
  // at all says so up front instead of failing silently once turned on.
  useEffect(() => {
    let live = true;
    shell
      .notificationPermission(false)
      .then((p) => live && setPerm(p))
      .catch(() => live && setPerm("unknown"));
    return () => {
      live = false;
    };
  }, [value]);

  const note = perm && (value || perm === "unavailable") ? permissionNote(perm) : null;
  return (
    <Group title={t("settings.notifications.title")} hint={t("settings.notifications.hint")}>
      <Switch
        label={t("settings.notifications.show")}
        description={t("settings.notifications.showHint")}
        value={value}
        isDisabled={busy}
        changeAction={async (on) => {
          setBusy(true);
          try {
            if (on) setPerm(await shell.notificationPermission(true).catch((): NotificationPermission => "unknown"));
            onSaved(await api.putSettings({ system_notifications: on }));
          } catch (e) {
            fail(e);
          } finally {
            setBusy(false);
          }
        }}
      />
      {note && <Banner status={note.status} title={t(note.title)} description={note.hint ? t(note.hint) : undefined} collapsible={false} />}
    </Group>
  );
}
