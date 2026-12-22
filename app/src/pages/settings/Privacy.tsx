import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { HStack, VStack } from "@astryxdesign/core/Layout";
import { Text } from "@astryxdesign/core/Text";
import { Button } from "@astryxdesign/core/Button";
import { Switch } from "@astryxdesign/core/Switch";
import { MultiSelector } from "@astryxdesign/core/MultiSelector";
import { CheckboxInput } from "@astryxdesign/core/CheckboxInput";
import { useToast } from "@astryxdesign/core/Toast";

import { api, type MaskingConfig, type MaskingState, type Project } from "../../api";
import { payload, subscribe } from "../../events";
import { errorText } from "../../util";
import { Group } from "./Group";
import { toggleCategory } from "./logic";

/** Settings → Privacy: sensitive-data masking (on/off, projects, categories). */
export function PrivacyGroup({ projects }: { projects: Project[] }) {
  const { t } = useTranslation();
  const toast = useToast();
  const [state, setState] = useState<MaskingState | null>(null);
  const [allProjects, setAllProjects] = useState(true);
  const [selected, setSelected] = useState<string[]>([]);
  const [cats, setCats] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const fail = useCallback((e: unknown) => toast({ body: errorText(e, t), type: "error" }), [t, toast]);

  const apply = useCallback((st: MaskingState) => {
    setState(st);
    setAllProjects(!st.config.projects || st.config.projects.length === 0);
    setSelected(st.config.projects ?? []);
    setCats(st.config.categories);
  }, []);

  useEffect(() => {
    const load = () => api.masking().then(apply).catch(fail);
    void load();
    return subscribe((ev) => {
      if (ev.event === "open") void load();
      else if (ev.event === "privacy") {
        const p = payload<MaskingState>(ev);
        if (p?.config) apply(p);
      }
    });
  }, [apply, fail]);

  if (!state) return null;
  const c = state.config;
  const put = async (p: Partial<MaskingConfig>): Promise<boolean> => {
    setBusy(true);
    try {
      apply(await api.putMasking(p));
      return true;
    } catch (e) {
      fail(e);
      return false;
    } finally {
      setBusy(false);
    }
  };
  const wantProjects = allProjects ? [] : selected;
  const dirty =
    JSON.stringify(wantProjects) !== JSON.stringify(c.projects && c.projects.length > 0 ? c.projects : []) ||
    JSON.stringify(cats) !== JSON.stringify(c.categories);

  return (
    <Group title={t("settings.privacy.title")} hint={t("settings.privacy.hint")}>
      <Switch
        label={t("settings.privacy.masking")}
        description={t("settings.privacy.maskingHint")}
        value={c.enabled}
        isDisabled={busy}
        changeAction={async (on) => {
          await put({ enabled: on });
        }}
      />
      <Switch label={t("settings.privacy.allProjects")} value={allProjects} onChange={setAllProjects} />
      {!allProjects && (
        <MultiSelector
          label={t("settings.privacy.projects")}
          options={projects.filter((p) => !p.archived).map((p) => ({ value: p.id, label: p.name }))}
          value={selected}
          onChange={setSelected}
          triggerDisplay="badges"
          hasSearch
          placeholder={t("agents.pickProjects")}
          emptyText={t("agents.noProjects")}
        />
      )}
      <VStack gap={2}>
        <Text type="label">{t("settings.privacy.categories")}</Text>
        {state.categories.map((k) => (
          <CheckboxInput
            key={k}
            label={t(`settings.privacy.cat.${k}`, { defaultValue: k })}
            description={t(`settings.privacy.catHint.${k}`, { defaultValue: "" })}
            value={cats.includes(k)}
            onChange={(on) => setCats(toggleCategory(cats, k, on, state.categories))}
          />
        ))}
      </VStack>
      <HStack>
        <Button
          variant="primary"
          label={t("common.save")}
          isDisabled={!dirty || busy || (!allProjects && selected.length === 0)}
          clickAction={async () => {
            if (await put({ projects: wantProjects, categories: cats })) toast({ body: t("settings.saved") });
          }}
        />
      </HStack>
    </Group>
  );
}
