import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { HStack, VStack, StackItem } from "@astryxdesign/core/Layout";
import { Card } from "@astryxdesign/core/Card";
import { Text } from "@astryxdesign/core/Text";
import { Button } from "@astryxdesign/core/Button";
import { Switch } from "@astryxdesign/core/Switch";
import { TextInput } from "@astryxdesign/core/TextInput";
import { Selector } from "@astryxdesign/core/Selector";
import { MultiSelector } from "@astryxdesign/core/MultiSelector";
import { Token } from "@astryxdesign/core/Token";
import { useToast } from "@astryxdesign/core/Toast";

import { api, type KeywordMode, type KeywordsConfig, type KeywordsState, type Project } from "../../api";
import { payload, subscribe } from "../../events";
import { errorText } from "../../util";
import { Group } from "./Group";
import { keywordProblem } from "./logic";

/** Settings → Alerts: keywords that mark matching messages for agents and notify the owner. */
export function AlertsGroup({ projects }: { projects: Project[] }) {
  const { t } = useTranslation();
  const toast = useToast();
  const [state, setState] = useState<KeywordsState | null>(null);
  const [text, setText] = useState("");
  const [mode, setMode] = useState<KeywordMode>("word");
  const [scope, setScope] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const fail = useCallback((e: unknown) => toast({ body: errorText(e, t), type: "error" }), [t, toast]);

  useEffect(() => {
    const load = () => api.keywords().then(setState).catch(fail);
    void load();
    return subscribe((ev) => {
      if (ev.event === "open") void load();
      else if (ev.event === "alerts") {
        const p = payload<KeywordsState>(ev);
        if (p?.config) setState(p);
      }
    });
  }, [fail]);

  if (!state) return null;
  const c = state.config;
  const put = async (p: Partial<KeywordsConfig>): Promise<boolean> => {
    setBusy(true);
    try {
      setState(await api.putKeywords(p));
      return true;
    } catch (e) {
      fail(e);
      return false;
    } finally {
      setBusy(false);
    }
  };
  const problem = text ? keywordProblem(c.words, text, mode, state.max_words) : "empty";
  const pname = (id: string) => projects.find((p) => p.id === id)?.name ?? id;
  const add = async () => {
    if (problem) return;
    if (await put({ words: [...c.words, { text: text.trim(), mode, projects: scope }] })) {
      setText("");
      setScope([]);
    }
  };

  return (
    <Group title={t("settings.alerts.title")} hint={t("settings.alerts.hint")}>
      <Switch
        label={t("settings.alerts.enabled")}
        description={t("settings.alerts.enabledHint")}
        value={c.enabled}
        isDisabled={busy}
        changeAction={async (on) => {
          await put({ enabled: on });
        }}
      />
      <Switch
        label={t("settings.alerts.notify")}
        description={t("settings.alerts.notifyHint")}
        value={c.notify}
        isDisabled={busy}
        changeAction={async (on) => {
          await put({ notify: on });
        }}
      />
      <VStack gap={2}>
        <Text type="label">{t("settings.alerts.words", { n: c.words.length, max: state.max_words })}</Text>
        {c.words.length === 0 ? (
          <Text type="supporting" color="secondary">
            {t("settings.alerts.none")}
          </Text>
        ) : (
          <Card padding={2}>
            <VStack gap={2}>
              {c.words.map((w) => (
                <HStack key={w.id} gap={2} vAlign="center">
                  <StackItem size="fill">
                    <HStack gap={2} vAlign="center">
                      <Text type="label">{w.text}</Text>
                      <Token size="sm" label={t(`settings.alerts.mode.${w.mode}`)} />
                      {w.projects.length === 0 ? (
                        <Token size="sm" label={t("settings.alerts.allProjects")} />
                      ) : (
                        w.projects.map((id) => <Token key={id} size="sm" label={pname(id)} />)
                      )}
                    </HStack>
                  </StackItem>
                  <Button
                    size="sm"
                    label={t("settings.alerts.remove")}
                    isDisabled={busy}
                    clickAction={async () => {
                      await put({ words: c.words.filter((x) => x.id !== w.id) });
                    }}
                  />
                </HStack>
              ))}
            </VStack>
          </Card>
        )}
      </VStack>
      <VStack gap={2}>
        <TextInput
          label={t("settings.alerts.newWord")}
          placeholder={t("settings.alerts.newWordPlaceholder")}
          value={text}
          onChange={setText}
          status={text && problem && problem !== "empty" ? { type: "error", message: t(`settings.alerts.problem.${problem}`) } : undefined}
        />
        <HStack gap={3}>
          <Selector
            label={t("settings.alerts.match")}
            options={[
              { value: "word", label: t("settings.alerts.mode.word") },
              { value: "contains", label: t("settings.alerts.mode.contains") },
            ]}
            value={mode}
            onChange={(v) => v && setMode(v as KeywordMode)}
            width={220}
          />
          <MultiSelector
            label={t("settings.alerts.projects")}
            options={projects.filter((p) => !p.archived).map((p) => ({ value: p.id, label: p.name }))}
            value={scope}
            onChange={setScope}
            triggerDisplay="badges"
            hasSearch
            placeholder={t("settings.alerts.allProjects")}
            emptyText={t("agents.noProjects")}
          />
        </HStack>
        <HStack>
          <Button variant="primary" label={t("settings.alerts.add")} isDisabled={!!problem || busy} clickAction={add} />
        </HStack>
      </VStack>
    </Group>
  );
}
