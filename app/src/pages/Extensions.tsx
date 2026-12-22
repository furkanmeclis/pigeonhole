import { useCallback, useEffect, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { open as openFile } from "@tauri-apps/plugin-dialog";
import { openUrl } from "@tauri-apps/plugin-opener";
import { HStack, VStack, StackItem } from "@astryxdesign/core/Layout";
import { Grid } from "@astryxdesign/core/Grid";
import { Card } from "@astryxdesign/core/Card";
import { List, ListItem } from "@astryxdesign/core/List";
import { Heading, Text } from "@astryxdesign/core/Text";
import { Divider } from "@astryxdesign/core/Divider";
import { Button } from "@astryxdesign/core/Button";
import { Switch } from "@astryxdesign/core/Switch";
import { Badge } from "@astryxdesign/core/Badge";
import { Banner } from "@astryxdesign/core/Banner";
import { Code } from "@astryxdesign/core/Code";
import { Icon } from "@astryxdesign/core/Icon";
import { NumberInput } from "@astryxdesign/core/NumberInput";
import { Selector } from "@astryxdesign/core/Selector";
import { MultiSelector } from "@astryxdesign/core/MultiSelector";
import { CheckboxInput } from "@astryxdesign/core/CheckboxInput";
import { TextInput } from "@astryxdesign/core/TextInput";
import { ProgressBar } from "@astryxdesign/core/ProgressBar";
import { Spinner } from "@astryxdesign/core/Spinner";
import { useToast } from "@astryxdesign/core/Toast";
import { CheckCircle2, CircleAlert, AudioLines, ShieldCheck } from "lucide-react";

import {
  api,
  type ExtInfo,
  type Project,
  type RedactConfig,
  type RedactState,
  type TranscribeConfig,
  type TranscribeState,
  type TranscribeTest,
} from "../api";
import { payload, subscribe } from "../events";
import { Snippet } from "../components/common";
import { errorText } from "../util";
import { isWindows } from "../platform";
import { checklist, formatBytes, isRedactState, LANGUAGES, missingFromError, modelLabelKey, toggleCategory, validLanguage } from "./Extensions.logic";

const BREW_URL = "https://brew.sh";
// Windows builds of whisper-cli (the opener capability allows only this page and brew.sh).
const WHISPER_RELEASES_URL = "https://github.com/ggml-org/whisper.cpp/releases";

type Draft = Pick<TranscribeConfig, "language" | "max_seconds" | "concurrency" | "video" | "keyframes" | "keyframe_every_s"> & {
  allProjects: boolean;
  projects: string[];
};

function toDraft(c: TranscribeConfig): Draft {
  return {
    language: c.language,
    max_seconds: c.max_seconds,
    concurrency: c.concurrency,
    video: c.video,
    keyframes: c.keyframes,
    keyframe_every_s: c.keyframe_every_s,
    allProjects: !c.projects || c.projects.length === 0,
    projects: c.projects ?? [],
  };
}

function Section({ title, hint, children }: { title: string; hint?: string; children: ReactNode }) {
  return (
    <Grid columns={{ minWidth: 300, max: 2 }} gap={8}>
      <VStack gap={1}>
        <Heading level={3} accessibilityLevel={2}>
          {title}
        </Heading>
        {hint && (
          <Text type="supporting" color="secondary">
            {hint}
          </Text>
        )}
      </VStack>
      <VStack gap={3}>{children}</VStack>
    </Grid>
  );
}

function CheckRow({ ok, label, detail, action }: { ok: boolean; label: string; detail: string; action?: ReactNode }) {
  return (
    <HStack gap={2} vAlign="center">
      <Icon icon={ok ? CheckCircle2 : CircleAlert} size="sm" color={ok ? "success" : "warning"} />
      <StackItem size="fill">
        <VStack gap={0}>
          <Text type="label">{label}</Text>
          <Text type="supporting" color="secondary">
            {detail}
          </Text>
        </VStack>
      </StackItem>
      {action}
    </HStack>
  );
}

/** The sensitive-data masking extension: on/off, projects and categories. */
function RedactCard({ state, projects, onSaved, fail }: { state: RedactState; projects: Project[]; onSaved: (s: RedactState) => void; fail: (e: unknown) => void }) {
  const { t } = useTranslation();
  const toast = useToast();
  const c = state.config;
  const [allProjects, setAllProjects] = useState(!c.projects || c.projects.length === 0);
  const [selected, setSelected] = useState<string[]>(c.projects ?? []);
  const [cats, setCats] = useState<string[]>(c.categories);
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    setAllProjects(!c.projects || c.projects.length === 0);
    setSelected(c.projects ?? []);
    setCats(c.categories);
  }, [c]);

  const put = async (p: Partial<RedactConfig>): Promise<boolean> => {
    setBusy(true);
    try {
      onSaved(await api.putRedact(p));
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
    <VStack gap={4}>
      <Card padding={0}>
        <List density="balanced">
          <ListItem
            label={t("extensions.redact.name")}
            description={t("extensions.redact.description")}
            startContent={<Icon icon={ShieldCheck} size="sm" />}
            endContent={
              <Switch
                label={t("extensions.enable")}
                isLabelHidden
                value={c.enabled}
                isDisabled={busy}
                changeAction={async (on) => {
                  await put({ enabled: on });
                }}
              />
            }
            isSelected
          />
        </List>
      </Card>
      <Section title={t("extensions.redact.settings")} hint={t("extensions.redact.settingsHint")}>
        <Switch label={t("extensions.transcribe.allProjects")} value={allProjects} onChange={setAllProjects} />
        {!allProjects && (
          <MultiSelector
            label={t("extensions.transcribe.projects")}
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
          <Text type="label">{t("extensions.redact.categories")}</Text>
          {state.categories.map((k) => (
            <CheckboxInput
              key={k}
              label={t(`extensions.redact.cat.${k}`, { defaultValue: k })}
              description={t(`extensions.redact.catHint.${k}`, { defaultValue: "" })}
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
      </Section>
    </VStack>
  );
}

export default function Extensions() {
  const { t } = useTranslation();
  const toast = useToast();
  const [exts, setExts] = useState<ExtInfo[] | null>(null);
  const [s, setS] = useState<TranscribeState | null>(null);
  const [draft, setDraft] = useState<Draft | null>(null);
  const [projects, setProjects] = useState<Project[]>([]);
  const [missing, setMissing] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const [test, setTest] = useState<TranscribeTest | null>(null);
  const [testing, setTesting] = useState(false);
  const [langText, setLangText] = useState("");
  const [red, setRed] = useState<RedactState | null>(null);
  const fail = useCallback((e: unknown) => toast({ body: errorText(e, t), type: "error" }), [t, toast]);

  const apply = useCallback((st: TranscribeState) => {
    setS(st);
    setDraft(toDraft(st.config));
    setExts((xs) => (xs ? xs.map((x) => (x.id === "transcribe" ? { ...x, enabled: st.config.enabled } : x)) : xs));
  }, []);

  const applyRedact = useCallback((st: RedactState) => {
    setRed(st);
    setExts((xs) => (xs ? xs.map((x) => (x.id === "redact" ? { ...x, enabled: st.config.enabled } : x)) : xs));
  }, []);

  const refresh = useCallback(async () => {
    try {
      const [xs, st, rd] = await Promise.all([api.extensions(), api.transcribe(), api.redact()]);
      setExts(xs);
      apply(st);
      setRed(rd);
    } catch (e) {
      fail(e);
    }
  }, [apply, fail]);

  useEffect(() => {
    void refresh();
    api.projects().then(setProjects).catch(() => setProjects([]));
    return subscribe((ev) => {
      if (ev.event === "open") void refresh();
      else if (ev.event === "extensions") {
        const p = payload<TranscribeState | RedactState>(ev);
        if (isRedactState(p)) applyRedact(p);
        else if (p) apply(p);
      } else if (ev.event === "model_download") {
        const p = payload<TranscribeState["download"]>(ev);
        if (p) {
          setS((cur) => (cur ? { ...cur, download: p } : cur));
          if (p.status !== "running") void refresh();
        }
      } else if (ev.event === "jobs") {
        const p = payload<{ running: number; queued: number }>(ev);
        if (p) setS((cur) => (cur ? { ...cur, jobs: p } : cur));
      }
    });
  }, [apply, applyRedact, refresh]);

  const put = async (p: Partial<TranscribeConfig>): Promise<boolean> => {
    setBusy(true);
    try {
      apply(await api.putTranscribe(p));
      setMissing([]);
      return true;
    } catch (e) {
      const m = missingFromError(e);
      if (m.length > 0) setMissing(m);
      else fail(e);
      return false;
    } finally {
      setBusy(false);
    }
  };

  const choose = async (field: "whisper_path" | "ffmpeg_path" | "model_path") => {
    try {
      const path = await openFile({ multiple: false, directory: false });
      if (typeof path !== "string" || path === "") return;
      await put(field === "model_path" ? { model: "custom", model_path: path } : { [field]: path });
    } catch (e) {
      fail(e);
    }
  };

  if (!exts || !s || !draft || !red) return <Spinner size="lg" label={t("common.loading")} />;

  const cl = checklist(s);
  const dl = s.download;
  const downloading = dl?.status === "running";
  const c = s.config;
  const dirty =
    JSON.stringify({ ...draft, projects: draft.allProjects ? [] : draft.projects }) !==
    JSON.stringify({ ...toDraft(c), projects: toDraft(c).allProjects ? [] : toDraft(c).projects });
  const langOk = validLanguage(draft.language);

  return (
    <VStack gap={6} maxWidth={980}>
      <Card padding={0}>
        <List density="balanced">
          {exts
            .filter((x) => x.id === "transcribe")
            .map((x) => (
              <ListItem
                key={x.id}
                label={t(`extensions.${x.id}.name`)}
                description={t(`extensions.${x.id}.description`)}
                startContent={<Icon icon={AudioLines} size="sm" />}
                endContent={
                  <Switch
                    label={t("extensions.enable")}
                    isLabelHidden
                    value={x.enabled}
                    isDisabled={busy || (!x.enabled && !cl.ready)}
                    changeAction={async (on) => {
                      await put({ enabled: on });
                    }}
                  />
                }
                isSelected
              />
            ))}
        </List>
      </Card>
      {!c.enabled && !cl.ready && (
        <Text type="supporting" color="secondary">
          {t("extensions.enableHint")}
        </Text>
      )}
      {missing.length > 0 && (
        <Banner
          status="warning"
          title={t("extensions.setupIncomplete")}
          description={missing.map((m) => t(`extensions.missing.${m}`, { defaultValue: m })).join(", ")}
          collapsible={false}
        />
      )}

      <Section title={t("extensions.transcribe.setup")} hint={t("extensions.transcribe.setupHint")}>
        <CheckRow
          ok={cl.whisper}
          label="whisper-cli"
          detail={cl.whisper ? s.discovery.whisper.path : t("extensions.transcribe.notFound")}
          action={<Button size="sm" label={t("extensions.choose")} isDisabled={busy} clickAction={() => choose("whisper_path")} />}
        />
        <CheckRow
          ok={cl.ffmpeg}
          label="ffmpeg"
          detail={
            cl.ffmpeg
              ? [s.discovery.ffmpeg.path, s.discovery.ffmpeg.version].filter(Boolean).join(" · ")
              : t("extensions.transcribe.notFound")
          }
          action={<Button size="sm" label={t("extensions.choose")} isDisabled={busy} clickAction={() => choose("ffmpeg_path")} />}
        />
        <CheckRow
          ok={cl.model}
          label={t("extensions.transcribe.modelLabel")}
          detail={cl.model ? (c.model === "custom" ? c.model_path : c.model) : t("extensions.transcribe.modelMissing")}
        />
        {s.discovery.install_command && (
          <VStack gap={2}>
            <Text type="supporting">{t("extensions.transcribe.installHint")}</Text>
            <Snippet code={s.discovery.install_command} title={isWindows ? "PowerShell" : "Terminal"} copyLabel={t("common.copy")} size="sm" />
            {!isWindows && !s.discovery.brew && (
              <VStack gap={1}>
                <Text type="supporting" color="secondary">
                  {t("extensions.transcribe.noBrew")}
                </Text>
                <HStack>
                  <Button label={t("extensions.transcribe.openBrew")} clickAction={async () => {
                    await openUrl(BREW_URL).catch(fail);
                  }} />
                </HStack>
              </VStack>
            )}
          </VStack>
        )}
        {s.discovery.whisper_url && !cl.whisper && (
          <VStack gap={1}>
            <Text type="supporting">{t("extensions.transcribe.whisperDownload")}</Text>
            <HStack>
              <Button label={t("extensions.transcribe.openWhisperReleases")} clickAction={async () => {
                await openUrl(WHISPER_RELEASES_URL).catch(fail);
              }} />
            </HStack>
          </VStack>
        )}
        <HStack>
          <Button variant="ghost" label={t("extensions.checkAgain")} clickAction={refresh} />
        </HStack>
      </Section>
      <Divider />

      <Section title={t("extensions.transcribe.model.title")} hint={t("extensions.transcribe.model.hint", { ram: formatBytes(s.ram_bytes) })}>
        <Selector
          label={t("extensions.transcribe.model.pick")}
          options={[
            ...s.models.map((m) => ({
              value: m.id,
              label: t(modelLabelKey(m), {
                id: m.id,
                size: formatBytes(m.size),
                speed: t(`extensions.transcribe.model.speed.${m.speed}`, { defaultValue: m.speed }),
                quality: t(`extensions.transcribe.model.quality.${m.quality}`, { defaultValue: m.quality }),
              }),
            })),
            ...(c.model === "custom" ? [{ value: "custom", label: t("extensions.transcribe.model.custom") }] : []),
          ]}
          value={c.model}
          isDisabled={busy || downloading}
          onChange={(v) => v && v !== c.model && v !== "custom" && void put({ model: v, model_path: "" })}
          width={420}
        />
        {c.model !== "custom" &&
          s.models
            .filter((m) => m.id === c.model)
            .map((m) =>
              m.present ? (
                <HStack key={m.id}>
                  <Badge label={t("extensions.transcribe.model.installed")} variant="success" />
                </HStack>
              ) : downloading && dl?.id === m.id ? (
                <VStack key={m.id} gap={2}>
                  <ProgressBar
                    label={t("extensions.transcribe.model.downloading")}
                    value={dl.done}
                    max={dl.total || m.size}
                    hasValueLabel
                    formatValueLabel={(v, max) => `${formatBytes(v)} / ${formatBytes(max)}`}
                  />
                  <HStack>
                    <Button label={t("common.cancel")} clickAction={async () => {
                        await api.cancelDownload(m.id).catch(fail);
                      }} />
                  </HStack>
                </VStack>
              ) : (
                <VStack key={m.id} gap={2}>
                  {dl && dl.id === m.id && dl.status === "failed" && (
                    <Banner status="error" title={t("extensions.transcribe.model.failed")} description={dl.error ?? ""} collapsible={false} />
                  )}
                  <HStack>
                    <Button
                      variant="primary"
                      label={t("extensions.transcribe.model.download", { size: formatBytes(m.size) })}
                      isDisabled={downloading}
                      clickAction={async () => {
                        await api.downloadModel(m.id).catch(fail);
                      }}
                    />
                  </HStack>
                </VStack>
              ),
            )}
        <HStack>
          <Button variant="ghost" label={t("extensions.transcribe.model.useFile")} isDisabled={busy} clickAction={() => choose("model_path")} />
        </HStack>
      </Section>
      <Divider />

      <Section title={t("extensions.transcribe.settings")} hint={t("extensions.transcribe.settingsHint")}>
        <Switch
          label={t("extensions.transcribe.allProjects")}
          value={draft.allProjects}
          onChange={(v) => setDraft({ ...draft, allProjects: v })}
        />
        {!draft.allProjects && (
          <MultiSelector
            label={t("extensions.transcribe.projects")}
            options={projects.filter((p) => !p.archived).map((p) => ({ value: p.id, label: p.name }))}
            value={draft.projects}
            onChange={(v) => setDraft({ ...draft, projects: v })}
            triggerDisplay="badges"
            hasSearch
            placeholder={t("agents.pickProjects")}
            emptyText={t("agents.noProjects")}
          />
        )}
        <Selector
          label={t("extensions.transcribe.language")}
          options={[
            ...LANGUAGES.map((l) => ({ value: l, label: t(`extensions.transcribe.lang.${l}`) })),
            { value: "other", label: t("extensions.transcribe.lang.other") },
          ]}
          value={LANGUAGES.includes(draft.language) ? draft.language : "other"}
          onChange={(v) => {
            if (!v) return;
            if (v === "other") {
              setLangText("");
              setDraft({ ...draft, language: "" });
            } else setDraft({ ...draft, language: v });
          }}
          width={280}
        />
        {!LANGUAGES.includes(draft.language) && (
          <TextInput
            label={t("extensions.transcribe.langCode")}
            description={t("extensions.transcribe.langCodeHint")}
            value={langText || draft.language}
            onChange={(v) => {
              const code = v.trim().toLowerCase();
              setLangText(code);
              setDraft({ ...draft, language: code });
            }}
            width={160}
          />
        )}
        <NumberInput
          label={t("extensions.transcribe.maxSeconds")}
          description={t("extensions.transcribe.maxSecondsHint")}
          value={draft.max_seconds}
          min={10}
          max={3600}
          isIntegerOnly
          hasNumberSteppers
          units={t("extensions.transcribe.seconds")}
          width={280}
          onChange={(v) => setDraft({ ...draft, max_seconds: Math.min(3600, Math.max(10, Math.round(v))) })}
        />
        <NumberInput
          label={t("extensions.transcribe.concurrency")}
          description={t("extensions.transcribe.concurrencyHint")}
          value={draft.concurrency}
          min={1}
          max={4}
          isIntegerOnly
          hasNumberSteppers
          width={280}
          onChange={(v) => setDraft({ ...draft, concurrency: Math.min(4, Math.max(1, Math.round(v))) })}
        />
        <Switch
          label={t("extensions.transcribe.video")}
          description={t("extensions.transcribe.videoHint")}
          value={draft.video}
          onChange={(v) => setDraft({ ...draft, video: v })}
        />
        <Switch
          label={t("extensions.transcribe.keyframes")}
          description={t("extensions.transcribe.keyframesHint")}
          value={draft.keyframes}
          isDisabled={!draft.video}
          onChange={(v) => setDraft({ ...draft, keyframes: v })}
        />
        {draft.video && draft.keyframes && (
          <NumberInput
            label={t("extensions.transcribe.keyframeEvery")}
            value={draft.keyframe_every_s}
            min={5}
            max={120}
            isIntegerOnly
            hasNumberSteppers
            units={t("extensions.transcribe.seconds")}
            width={280}
            onChange={(v) => setDraft({ ...draft, keyframe_every_s: Math.min(120, Math.max(5, Math.round(v))) })}
          />
        )}
        <HStack>
          <Button
            variant="primary"
            label={t("common.save")}
            isDisabled={!dirty || !langOk || busy || (!draft.allProjects && draft.projects.length === 0)}
            clickAction={async () => {
              const ok = await put({
                language: draft.language,
                max_seconds: draft.max_seconds,
                concurrency: draft.concurrency,
                video: draft.video,
                keyframes: draft.keyframes,
                keyframe_every_s: draft.keyframe_every_s,
                projects: draft.allProjects ? [] : draft.projects,
              });
              if (ok) toast({ body: t("settings.saved") });
            }}
          />
        </HStack>
      </Section>
      <Divider />

      <Section title={t("extensions.transcribe.test")} hint={t("extensions.transcribe.testHint")}>
        <HStack>
          <Button
            label={t("extensions.transcribe.runTest")}
            isDisabled={!cl.ready || testing}
            clickAction={async () => {
              setTesting(true);
              setTest(null);
              try {
                setTest(await api.testTranscribe());
              } catch (e) {
                fail(e);
              } finally {
                setTesting(false);
              }
            }}
          />
          {testing && <Spinner size="sm" label={t("extensions.transcribe.testing")} />}
        </HStack>
        {test &&
          (test.ok ? (
            <VStack gap={1}>
              <Text type="label">{t("extensions.transcribe.testOk", { ms: test.ms })}</Text>
              <Code>{test.text}</Code>
            </VStack>
          ) : (
            <Banner
              status="error"
              title={t("extensions.transcribe.testFailed")}
              description={t(`extensions.transcribe.error.${test.error}`, { defaultValue: test.error })}
              collapsible={false}
            />
          ))}
        {(s.jobs.running > 0 || s.jobs.queued > 0) && (
          <Text type="supporting" color="secondary">
            {t("extensions.transcribe.jobs", { running: s.jobs.running, queued: s.jobs.queued })}
          </Text>
        )}
      </Section>
      <Divider />

      <RedactCard state={red} projects={projects} onSaved={applyRedact} fail={fail} />
    </VStack>
  );
}
