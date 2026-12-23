import { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { HStack, VStack, StackItem } from "@astryxdesign/core/Layout";
import { Card } from "@astryxdesign/core/Card";
import { Text } from "@astryxdesign/core/Text";
import { Button } from "@astryxdesign/core/Button";
import { IconButton } from "@astryxdesign/core/IconButton";
import { Switch } from "@astryxdesign/core/Switch";
import { SegmentedControl, SegmentedControlItem } from "@astryxdesign/core/SegmentedControl";
import { TimeInput, type ISOTimeString } from "@astryxdesign/core/TimeInput";
import { Token } from "@astryxdesign/core/Token";
import { Banner } from "@astryxdesign/core/Banner";
import { FieldStatus } from "@astryxdesign/core/FieldStatus";
import { Icon } from "@astryxdesign/core/Icon";
import { Table, pixel, proportional } from "@astryxdesign/core/Table";
import { useToast } from "@astryxdesign/core/Toast";
import { CalendarClock, Copy, Moon, Plus, Send, X } from "lucide-react";

import { api, type Project, type QueuedSend, type QuietConfig, type QuietHoursState, type QuietRange } from "../../api";
import { payload, subscribe } from "../../events";
import { usePrefs } from "../../prefs";
import { errorText, formatDateTime, formatTime } from "../../util";
import { Group } from "./Group";
import { copyDayToAll, crossesMidnight, dayNames, MAX_RANGES, nextRange, preset, quietProblems, summaryParts, type PresetId } from "./quiet";

/** Settings → Quiet hours: a weekly schedule of when agents may (or may not) send. */
export function QuietHoursGroup({ projects }: { projects: Project[] }) {
  const { t } = useTranslation();
  const { lang } = usePrefs();
  const toast = useToast();
  const [saved, setSaved] = useState<QuietHoursState | null>(null);
  const [draft, setDraft] = useState<QuietConfig | null>(null);
  const [busy, setBusy] = useState(false);
  const fail = useCallback((e: unknown) => toast({ body: errorText(e, t), type: "error" }), [t, toast]);

  useEffect(() => {
    const apply = (st: QuietHoursState, force: boolean) => {
      setSaved(st);
      // An edit in progress is kept; a change saved elsewhere replaces a clean draft.
      setDraft((d) => (force || !d ? st.config : d));
    };
    const load = (force: boolean) => api.quietHours().then((st) => apply(st, force), fail);
    void load(true);
    return subscribe((ev) => {
      if (ev.event === "open") void load(false);
      else if (ev.event === "quiet") {
        const p = payload<QuietHoursState>(ev);
        if (p?.config) setSaved(p);
      }
    });
  }, [fail]);

  const names = useMemo(() => dayNames(lang), [lang]);
  const longNames = useMemo(() => dayNames(lang, "long"), [lang]);

  if (!saved || !draft) return null;
  const problems = quietProblems(draft.days, draft.enabled, draft.mode);
  const dirty = JSON.stringify(draft) !== JSON.stringify(saved.config);
  const setDays = (days: QuietRange[][]) => setDraft({ ...draft, days });
  const setRange = (d: number, i: number, r: QuietRange) => setDays(draft.days.map((rs, j) => (j === d ? rs.map((x, k) => (k === i ? r : x)) : rs)));

  const save = async () => {
    setBusy(true);
    try {
      const st = await api.putQuietHours(draft);
      setSaved(st);
      setDraft(st.config);
      toast({ body: t("settings.saved") });
    } catch (e) {
      fail(e);
    } finally {
      setBusy(false);
    }
  };

  const schedule = summaryParts(draft, names, t("settings.quiet.everyDay"));
  const summary = !draft.enabled
    ? t("settings.quiet.summaryOff")
    : !schedule
      ? t(draft.mode === "allow" ? "settings.quiet.summaryNever" : "settings.quiet.summaryAlways")
      : t(draft.mode === "allow" ? "settings.quiet.summaryAllow" : "settings.quiet.summaryBlock", { schedule });
  const outside = draft.enabled && schedule ? t(draft.queue ? "settings.quiet.summaryQueue" : "settings.quiet.summaryRefuse") : "";
  const st = saved.state;

  return (
    <Group title={t("settings.quiet.title")} hint={t("settings.quiet.hint")}>
      {st.broken && <Banner status="error" title={t("settings.quiet.broken")} collapsible={false} />}
      <Switch label={t("settings.quiet.enabled")} description={t("settings.quiet.enabledHint")} value={draft.enabled} onChange={(on) => setDraft({ ...draft, enabled: on })} />
      <VStack gap={1}>
        <Text type="label">{t("settings.quiet.mode")}</Text>
        <SegmentedControl label={t("settings.quiet.mode")} value={draft.mode} onChange={(v) => setDraft({ ...draft, mode: v as QuietConfig["mode"] })}>
          <SegmentedControlItem value="allow" label={t("settings.quiet.modeAllow")} icon={<Icon icon={Send} />} />
          <SegmentedControlItem value="block" label={t("settings.quiet.modeBlock")} icon={<Icon icon={Moon} />} />
        </SegmentedControl>
      </VStack>
      <Switch label={t("settings.quiet.queue")} description={t("settings.quiet.queueHint")} value={draft.queue} onChange={(on) => setDraft({ ...draft, queue: on })} />

      <VStack gap={2}>
        <HStack gap={2} vAlign="center" wrap="wrap">
          <Text type="label">{t("settings.quiet.presets")}</Text>
          {(["weekdays", "everyday"] as PresetId[]).map((p) => (
            <Button key={p} size="sm" variant="secondary" label={t(`settings.quiet.preset.${p}`)} onClick={() => setDays(preset(p))} />
          ))}
        </HStack>
        <Card padding={2}>
          <VStack gap={1.5}>
            {draft.days.map((rs, d) => (
              <DayRow
                key={d}
                name={longNames[d]}
                ranges={rs}
                problem={problems.days[d]}
                onChange={(i, r) => setRange(d, i, r)}
                onAdd={() => setDays(draft.days.map((x, j) => (j === d ? [...x, nextRange(x)] : x)))}
                onRemove={(i) => setDays(draft.days.map((x, j) => (j === d ? x.filter((_, k) => k !== i) : x)))}
                onCopy={() => setDays(copyDayToAll(draft.days, d))}
              />
            ))}
          </VStack>
        </Card>
        {problems.noRanges && (
          <FieldStatus type="error" message={t("settings.quiet.problem.noRanges")} />
        )}
      </VStack>

      <VStack gap={0.5}>
        <HStack gap={1.5} vAlign="center">
          <Icon icon={CalendarClock} size="sm" />
          <Text weight="medium">{summary}</Text>
        </HStack>
        {outside && (
          <Text type="supporting" color="secondary">
            {outside}
          </Text>
        )}
        {saved.config.enabled && !dirty && (
          <Text type="supporting" color="secondary">
            {st.open
              ? st.until
                ? t("settings.quiet.nowOpenUntil", { when: formatDateTime(st.until, lang) })
                : t("settings.quiet.nowOpen")
              : st.until
                ? t("settings.quiet.nowClosedUntil", { when: formatDateTime(st.until, lang) })
                : t("settings.quiet.nowClosed")}
          </Text>
        )}
        <Text type="supporting" color="secondary">
          {t("settings.quiet.timezone", { zone: Intl.DateTimeFormat().resolvedOptions().timeZone })}
        </Text>
      </VStack>

      <HStack gap={2}>
        <Button variant="primary" label={t("common.save")} isDisabled={!dirty || problems.any || busy} clickAction={save} />
        <Button variant="ghost" label={t("settings.quiet.discard")} isDisabled={!dirty || busy} onClick={() => setDraft(saved.config)} />
      </HStack>

      <QueuedSends projects={projects} lang={lang} />
    </Group>
  );
}

function DayRow({
  name,
  ranges,
  problem,
  onChange,
  onAdd,
  onRemove,
  onCopy,
}: {
  name: string;
  ranges: QuietRange[];
  problem: string;
  onChange: (i: number, r: QuietRange) => void;
  onAdd: () => void;
  onRemove: (i: number) => void;
  onCopy: () => void;
}) {
  const { t } = useTranslation();
  return (
    <VStack gap={0.5}>
      <HStack gap={2} vAlign="center" wrap="wrap">
        <span className="quiet-day">
          <Text weight="medium">{name}</Text>
        </span>
        <StackItem size="fill">
          <HStack gap={2} vAlign="center" wrap="wrap">
            {ranges.length === 0 && (
              <Text type="supporting" color="secondary">
                {t("settings.quiet.noHours")}
              </Text>
            )}
            {ranges.map((r, i) => (
              <HStack key={i} gap={1} vAlign="center">
                <TimeInput
                  label={t("settings.quiet.from", { day: name })}
                  isLabelHidden
                  size="sm"
                  hourFormat="24h"
                  value={r.from as ISOTimeString}
                  onChange={(v) => onChange(i, { ...r, from: (v ?? "").slice(0, 5) })}
                />
                <Text color="secondary">–</Text>
                <TimeInput
                  label={t("settings.quiet.to", { day: name })}
                  isLabelHidden
                  size="sm"
                  hourFormat="24h"
                  value={r.to as ISOTimeString}
                  onChange={(v) => onChange(i, { ...r, to: (v ?? "").slice(0, 5) })}
                />
                {crossesMidnight(r) && <Token size="sm" label={t("settings.quiet.nextDay")} />}
                <IconButton size="sm" variant="ghost" label={t("settings.quiet.removeRange")} icon={<Icon icon={X} />} onClick={() => onRemove(i)} />
              </HStack>
            ))}
          </HStack>
        </StackItem>
        <IconButton size="sm" variant="ghost" label={t("settings.quiet.addRange")} icon={<Icon icon={Plus} />} isDisabled={ranges.length >= MAX_RANGES} onClick={onAdd} />
        <IconButton size="sm" variant="ghost" label={t("settings.quiet.copyToAll")} icon={<Icon icon={Copy} />} onClick={onCopy} />
      </HStack>
      {problem && (
        <FieldStatus type="error" message={t(`settings.quiet.problem.${problem}`, { max: MAX_RANGES })} />
      )}
    </VStack>
  );
}

/** Sends waiting for sending to open. Only who, where and what kind: never the content. */
function QueuedSends({ projects, lang }: { projects: Project[]; lang: string }) {
  const { t } = useTranslation();
  const toast = useToast();
  const [items, setItems] = useState<QueuedSend[]>([]);

  useEffect(() => {
    const load = () => api.sendQueue().then(setItems, () => {});
    void load();
    return subscribe((ev) => {
      if (ev.event === "open" || ev.event === "send_queue") void load();
    });
  }, []);

  const chatName = (jid: string) => {
    for (const p of projects) for (const m of p.members) if (m.jid === jid && m.display_name) return m.display_name;
    return jid.split("@")[0];
  };
  if (items.length === 0) return null;
  return (
    <VStack gap={2}>
      <Text type="label">{t("settings.quiet.queued", { count: items.length })}</Text>
      <Card padding={0}>
        <Table
          data={items}
          idKey="id"
          columns={[
            { key: "agent", header: t("settings.quiet.queueAgent"), width: proportional(1, { minWidth: 120 }), renderCell: (q: QueuedSend) => <Text weight="medium">{q.agent}</Text> },
            { key: "tool", header: t("settings.quiet.queueWhat"), width: proportional(1, { minWidth: 140 }), renderCell: (q: QueuedSend) => <Text>{t(`audit.actions.${q.tool}`)}</Text> },
            { key: "chat", header: t("settings.quiet.queueChat"), width: proportional(1, { minWidth: 140 }), renderCell: (q: QueuedSend) => <Text>{chatName(q.chat)}</Text> },
            {
              key: "created_at",
              header: t("settings.quiet.queueSince"),
              width: pixel(120),
              renderCell: (q: QueuedSend) => <Text type="supporting">{formatTime(q.created_at, lang)}</Text>,
            },
            {
              key: "actions",
              header: "",
              width: pixel(110),
              align: "end",
              renderCell: (q: QueuedSend) => (
                <Button
                  size="sm"
                  variant="ghost"
                  label={t("settings.quiet.cancelSend")}
                  clickAction={async () => {
                    try {
                      await api.cancelQueued(q.id);
                      setItems((xs) => xs.filter((x) => x.id !== q.id));
                    } catch (e) {
                      toast({ body: errorText(e, t), type: "error" });
                    }
                  }}
                />
              ),
            },
          ]}
        />
      </Card>
    </VStack>
  );
}
