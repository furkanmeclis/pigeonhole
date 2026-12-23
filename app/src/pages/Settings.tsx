import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { HStack, VStack } from "@astryxdesign/core/Layout";
import { Grid } from "@astryxdesign/core/Grid";
import { Heading, Text } from "@astryxdesign/core/Text";
import { Divider } from "@astryxdesign/core/Divider";
import { Banner } from "@astryxdesign/core/Banner";
import { Button } from "@astryxdesign/core/Button";
import { Switch } from "@astryxdesign/core/Switch";
import { NumberInput } from "@astryxdesign/core/NumberInput";
import { Selector } from "@astryxdesign/core/Selector";
import { SegmentedControl, SegmentedControlItem } from "@astryxdesign/core/SegmentedControl";
import { Icon } from "@astryxdesign/core/Icon";
import { useToast } from "@astryxdesign/core/Toast";
import { Monitor, Moon, Sun } from "lucide-react";

import { api, type Project, type Settings as S, type UiLocale, type UiTheme } from "../api";
import { PageSkeleton } from "../ui/PageSkeleton";
import { useApp } from "../App";
import { usePrefs } from "../prefs";
import { shell, type Autostart } from "../shell";
import { errorText } from "../util";
import { AlertsGroup } from "./settings/Alerts";
import { Group } from "./settings/Group";
import { NotificationsGroup } from "./settings/Notifications";
import { PrivacyGroup } from "./settings/Privacy";
import { QuietHoursGroup } from "./settings/QuietHours";

type NumKey = Exclude<keyof S, "ui_locale" | "ui_theme" | "kill_blocks_reading" | "system_notifications">;

/** Bounds enforced by the sidecar (limits: 1 … 2 × default; retention as below). */
export const BOUNDS: Record<NumKey, { min: number; max: number; def: number }> = {
  limits_agent_per_min: { min: 1, max: 12, def: 6 },
  limits_agent_per_hour: { min: 1, max: 120, def: 60 },
  limits_chat_per_hour: { min: 1, max: 40, def: 20 },
  limits_account_per_day: { min: 1, max: 400, def: 200 },
  retention_messages_days: { min: 1, max: 365, def: 30 },
  retention_audit_days: { min: 7, max: 365, def: 90 },
};

export function clampSetting(k: NumKey, v: number): number {
  const b = BOUNDS[k];
  return Math.min(b.max, Math.max(b.min, Math.round(v)));
}

export default function Settings() {
  const { t } = useTranslation();
  const toast = useToast();
  const prefs = usePrefs();
  const { status, refreshStatus, restartOnboarding } = useApp();
  const [saved, setSaved] = useState<S | null>(null);
  const [draft, setDraft] = useState<S | null>(null);
  const [autostart, setAutostart] = useState<Autostart | null>(null);
  const [projects, setProjects] = useState<Project[]>([]);
  const fail = useCallback((e: unknown) => toast({ body: errorText(e, t), type: "error" }), [t, toast]);

  useEffect(() => {
    api
      .settings()
      .then((s) => {
        setSaved(s);
        setDraft(s);
      })
      .catch(fail);
    api
      .projects()
      .then(setProjects)
      .catch(() => setProjects([]));
  }, [fail]);

  // Read again when the window gets focus: the owner may have changed it in System Settings.
  useEffect(() => {
    let live = true;
    const read = () =>
      shell
        .autostart()
        .then((s) => live && setAutostart(s))
        .catch(() => live && setAutostart("off"));
    void read();
    window.addEventListener("focus", read);
    return () => {
      live = false;
      window.removeEventListener("focus", read);
    };
  }, []);

  if (!draft || !saved) return <PageSkeleton rows={6} />;

  const num = (k: NumKey, label: string, hint: string, units?: string) => (
    <NumberInput
      label={label}
      description={t("settings.range", { hint, min: BOUNDS[k].min, max: BOUNDS[k].max, def: BOUNDS[k].def })}
      value={draft[k]}
      min={BOUNDS[k].min}
      max={BOUNDS[k].max}
      isIntegerOnly
      hasNumberSteppers
      units={units}
      width={280}
      onChange={(v) => setDraft({ ...draft, [k]: clampSetting(k, v) })}
    />
  );
  const dirty = (keys: NumKey[]) => keys.some((k) => draft[k] !== saved[k]);
  const save = async (keys: NumKey[]) => {
    try {
      const s = await api.putSettings(Object.fromEntries(keys.map((k) => [k, draft[k]])));
      setSaved(s);
      setDraft({ ...draft, ...Object.fromEntries(keys.map((k) => [k, s[k]])) });
      toast({ body: t("settings.saved") });
    } catch (e) {
      fail(e);
    }
  };
  const limitKeys: NumKey[] = ["limits_agent_per_min", "limits_agent_per_hour", "limits_chat_per_hour", "limits_account_per_day"];
  const retentionKeys: NumKey[] = ["retention_messages_days", "retention_audit_days"];

  return (
    <VStack gap={6} maxWidth={980}>
      <Group title={t("settings.appearance")} hint={t("settings.appearanceHint")}>
        <Selector
          label={t("settings.language")}
          options={[
            { value: "system", label: t("settings.langSystem") },
            { value: "en", label: "English" },
            { value: "tr", label: "Türkçe" },
          ]}
          value={prefs.locale}
          onChange={(v) => v && prefs.setLocale(v as UiLocale).catch(fail)}
          width={280}
        />
        <VStack gap={1}>
          <Text type="label">{t("settings.theme")}</Text>
          <SegmentedControl label={t("settings.theme")} value={prefs.theme} onChange={(v) => prefs.setTheme(v as UiTheme).catch(fail)}>
            <SegmentedControlItem value="system" label={t("settings.themeSystem")} icon={<Icon icon={Monitor} />} />
            <SegmentedControlItem value="light" label={t("settings.themeLight")} icon={<Icon icon={Sun} />} />
            <SegmentedControlItem value="dark" label={t("settings.themeDark")} icon={<Icon icon={Moon} />} />
          </SegmentedControl>
        </VStack>
      </Group>
      <Divider />
      <Group title={t("settings.limits")} hint={t("settings.limitsHint")}>
        {num("limits_agent_per_min", t("settings.agentPerMin"), t("settings.agentPerMinHint"))}
        {num("limits_agent_per_hour", t("settings.agentPerHour"), t("settings.agentPerHourHint"))}
        {num("limits_chat_per_hour", t("settings.chatPerHour"), t("settings.chatPerHourHint"))}
        {num("limits_account_per_day", t("settings.accountPerDay"), t("settings.accountPerDayHint"))}
        <HStack>
          <Button variant="primary" label={t("common.save")} isDisabled={!dirty(limitKeys)} clickAction={() => save(limitKeys)} />
        </HStack>
      </Group>
      <Divider />
      <Group title={t("settings.retention")} hint={t("settings.retentionHint")}>
        {num("retention_messages_days", t("settings.messagesDays"), t("settings.messagesDaysHint"), t("settings.days"))}
        {num("retention_audit_days", t("settings.auditDays"), t("settings.auditDaysHint"), t("settings.days"))}
        <HStack>
          <Button variant="primary" label={t("common.save")} isDisabled={!dirty(retentionKeys)} clickAction={() => save(retentionKeys)} />
        </HStack>
      </Group>
      <Divider />
      <Group title={t("settings.safety")} hint={t("settings.safetyHint")}>
        <Switch
          label={t("kill.label")}
          description={t("kill.hint")}
          value={status.kill}
          changeAction={async (on) => {
            try {
              await api.kill(on);
              await refreshStatus();
            } catch (e) {
              fail(e);
            }
          }}
        />
        <Switch
          label={t("kill.blocksReading")}
          description={t("kill.blocksReadingHint")}
          value={saved.kill_blocks_reading}
          changeAction={async (on) => {
            try {
              const s = await api.putSettings({ kill_blocks_reading: on });
              setSaved(s);
              setDraft({ ...draft, kill_blocks_reading: s.kill_blocks_reading });
            } catch (e) {
              fail(e);
            }
          }}
        />
      </Group>
      <Divider />
      <NotificationsGroup
        value={saved.system_notifications}
        onSaved={(s) => {
          setSaved(s);
          setDraft({ ...draft, system_notifications: s.system_notifications });
        }}
      />
      <Divider />
      <PrivacyGroup projects={projects} />
      <Divider />
      <AlertsGroup projects={projects} />
      <Divider />
      <QuietHoursGroup projects={projects} />
      <Divider />
      <Group title={t("settings.startup")} hint={t("settings.startupHint")}>
        <Switch
          label={t("settings.autostart")}
          description={t("settings.autostartHint")}
          value={autostart === "on"}
          isDisabled={autostart === null}
          changeAction={async (on) => {
            try {
              setAutostart(await shell.setAutostart(on));
            } catch {
              toast({ body: t("settings.autostartFailed"), type: "error" });
            }
          }}
        />
        {autostart === "blocked" && (
          <Banner status="warning" title={t("settings.autostartBlocked")} description={t("settings.autostartBlockedHint")} collapsible={false} />
        )}
        <HStack>
          <Button label={t("settings.rerunSetup")} onClick={restartOnboarding} />
        </HStack>
      </Group>
    </VStack>
  );
}
