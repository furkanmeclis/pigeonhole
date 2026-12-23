// The menu-bar popover (window "tray", tray.html): connection state, kill switch, send window
// usage, agents with open monitors and the latest activity. It reads the control API like the
// main window; Rust only positions, shows and hides it.

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { HStack, VStack, StackItem } from "@astryxdesign/core/Layout";
import { Heading, Text } from "@astryxdesign/core/Text";
import { Button } from "@astryxdesign/core/Button";
import { Badge } from "@astryxdesign/core/Badge";
import { Banner } from "@astryxdesign/core/Banner";
import { Icon } from "@astryxdesign/core/Icon";
import { AlertDialog } from "@astryxdesign/core/AlertDialog";
import { Tooltip } from "@astryxdesign/core/Tooltip";
import { Spinner } from "@astryxdesign/core/Spinner";
import { ChartColumn, Moon, OctagonPause, Play } from "lucide-react";

import { api, USER_ACTOR, type QuietHoursState, type ReportTotals, type Agent, type AuditEntry, type LimitWindow, type LimitsUsage, type MonitorInfo, type Project, type Status, type WaState } from "../api";
import { payload, subscribe } from "../events";
import { jobsLine, type Jobs } from "./jobs";
import { quietLine } from "./quiet";
import { trayLine } from "../pages/report/logic";
import { usePrefs } from "../prefs";
import { shell, type ShellState } from "../shell";
import { ConnectionDot } from "../components/common";
import { ConnectRequestCards } from "../components/ConnectRequests";
import { useConnectRequests } from "../connect";
import { useUpdateState } from "../updates";
import { resultVariant } from "../pages/Audit.actions";
import { activeAgents, prependRecent } from "./quota";
import { UsageBar } from "../ui/charts";
import { actionIcon, resultIcon } from "../ui/icons";

const TONE_COLOR = { accent: "accent", success: "success", warning: "warning", error: "error", secondary: "secondary" } as const;

const RECENT = 8;
const USAGE_POLL_MS = 5000;
/** While the panel is open and live, how often to ask Rust whether the sidecar is still up. */
const SHELL_POLL_MS = 5000;

function shortTime(ts: string, lang: string): string {
  const d = new Date(ts);
  return Number.isNaN(d.getTime()) ? "" : new Intl.DateTimeFormat(lang, { hour: "2-digit", minute: "2-digit", hourCycle: "h23" }).format(d);
}

export default function TrayPanel() {
  const { t } = useTranslation();
  const [shellState, setShellState] = useState<ShellState | null>(null);
  const [focused, setFocused] = useState(() => document.hasFocus());
  const ready = shellState?.ready ?? false;

  useEffect(() => {
    const onFocus = () => setFocused(true);
    const onBlur = () => setFocused(false);
    window.addEventListener("focus", onFocus);
    window.addEventListener("blur", onBlur);
    return () => {
      window.removeEventListener("focus", onFocus);
      window.removeEventListener("blur", onBlur);
    };
  }, []);

  const checkShell = useCallback(async () => {
    try {
      const s = await shell.state();
      setShellState((prev) => (prev && prev.ready === s.ready && prev.already_running === s.already_running && prev.locked === s.locked ? prev : s));
    } catch {
      // not allowed or not yet registered: keep waiting
    }
  }, []);

  // Escape closes the panel, like a menu.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") void shell.hidePopover();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  // Until the sidecar is up the control API cannot answer; ask Rust why every second. Once it
  // is up, keep asking slowly while the panel is open, so a sidecar that stops or is taken over
  // by another copy takes the panel out of the live view. API errors also trigger a check.
  useEffect(() => {
    if (ready && !focused) return;
    void checkShell();
    const h = setInterval(checkShell, ready ? SHELL_POLL_MS : 1000);
    return () => clearInterval(h);
  }, [ready, focused, checkShell]);

  return (
    <div className="tray-panel">
      {ready ? (
        <Live focused={focused} onApiError={checkShell} />
      ) : (
        <>
          <Header status={null} />
          <div className="tray-body">
            <VStack gap={3} hAlign="center" vAlign="center" height="100%">
              {shellState?.locked ? (
                <Banner
                  status="warning"
                  title={shellState.locked === "update_required" ? t("lock.requiredTitle") : t("lock.newerTitle")}
                  description={t("lock.trayBody")}
                  collapsible={false}
                  endContent={<Button size="sm" label={t("updates.trayView")} clickAction={() => shell.openMain()} />}
                />
              ) : shellState?.already_running ? (
                <Banner
                  status="error"
                  title={t("tray.alreadyRunning")}
                  collapsible={false}
                  endContent={<Button size="sm" label={t("tray.retry")} clickAction={() => shell.retry()} />}
                />
              ) : (
                <Spinner size="lg" label={t("tray.starting")} />
              )}
            </VStack>
          </div>
          <Footer />
        </>
      )}
    </div>
  );
}

function Header({ status }: { status: Status | null }) {
  return (
    <div className="tray-header">
      <HStack gap={2} vAlign="center">
        <img src="/logo.png" width={28} height={28} alt="" />
        <StackItem size="fill">
          <VStack gap={0}>
            <Heading level={3}>Pigeonhole</Heading>
            {status?.phone && (
              <Text type="supporting" color="secondary" hasTabularNumbers>
                {status.phone}
              </Text>
            )}
          </VStack>
        </StackItem>
        {status && <ConnectionDot state={status.state} />}
      </HStack>
    </div>
  );
}

function Footer() {
  const { t } = useTranslation();
  return (
    <div className="tray-footer">
      <HStack gap={2}>
        <StackItem size="fill">
          <Button variant="primary" label={t("tray.open")} clickAction={() => shell.openMain()} width="100%" />
        </StackItem>
        <Button variant="ghost" label={t("tray.quit")} clickAction={() => shell.quit()} />
      </HStack>
    </div>
  );
}

function Live({ focused, onApiError }: { focused: boolean; onApiError: () => void }) {
  const { t, i18n } = useTranslation();
  const { lang } = usePrefs();
  const [status, setStatus] = useState<Status | null>(null);
  const [usage, setUsage] = useState<LimitsUsage | null>(null);
  const [monitors, setMonitors] = useState<MonitorInfo[]>([]);
  const [agents, setAgents] = useState<Agent[]>([]);
  const [projects, setProjects] = useState<Project[]>([]);
  const [recent, setRecent] = useState<AuditEntry[] | null>(null);
  const [confirmResume, setConfirmResume] = useState(false);
  const [jobs, setJobs] = useState<Jobs>({ running: 0, queued: 0 });
  const [queued, setQueued] = useState(0);
  const [today, setToday] = useState<ReportTotals | null>(null);
  // The popover reads the update state each time it opens (no event permission here).
  const update = useUpdateState(false);
  const todayTimer = useRef<number | undefined>(undefined);
  const requests = useConnectRequests();

  // Transcription jobs (extension); a sidecar without the extension just leaves the line off.
  const loadJobs = useCallback(async () => {
    try {
      setJobs((await api.transcribe()).jobs);
    } catch {
      // keep the last value
    }
  }, []);

  const loadUsage = useCallback(async () => {
    try {
      setUsage(await api.limitsUsage());
    } catch {
      // keep the last values; the next poll or `open` event retries
    }
  }, []);

  // Names for monitors, targets and limit keys; refreshed when agents or projects change.
  const loadNames = useCallback(async () => {
    try {
      const [a, p] = await Promise.all([api.agents(), api.projects()]);
      setAgents(a);
      setProjects(p);
    } catch {
      // keep the names we have
    }
  }, []);

  const loadAll = useCallback(async () => {
    try {
      const [s, u, m, a, p, r] = await Promise.all([api.status(), api.limitsUsage(), api.monitors(), api.agents(), api.projects(), api.audit({ limit: RECENT })]);
      setStatus(s);
      setUsage(u);
      setMonitors(m);
      setAgents(a);
      setProjects(p);
      setRecent(r);
    } catch {
      // The sidecar may be gone: let the shell state decide. The event stream's `open`
      // triggers another try once it answers.
      onApiError();
    }
  }, [onApiError]);

  // Today's counts for the summary line; new activity refreshes them at most every 10 s.
  const loadToday = useCallback(async () => {
    try {
      setToday((await api.report("today")).totals);
    } catch {
      // keep the last line
    }
  }, []);
  const soonToday = useCallback(() => {
    if (todayTimer.current !== undefined) return;
    todayTimer.current = window.setTimeout(() => {
      todayTimer.current = undefined;
      void loadToday();
    }, 10_000);
  }, [loadToday]);
  useEffect(() => {
    // Also when nothing happens: a new day starts from zero.
    const id = window.setInterval(() => void loadToday(), 5 * 60_000);
    return () => {
      window.clearInterval(id);
      window.clearTimeout(todayTimer.current);
    };
  }, [loadToday]);

  const loadQueued = useCallback(async () => {
    try {
      setQueued((await api.sendQueue()).length);
    } catch {
      // keep the last value
    }
  }, []);

  useEffect(() => {
    void loadAll();
    void loadJobs();
    void loadQueued();
    void loadToday();
    return subscribe((ev) => {
      if (ev.event === "open") {
        void loadAll();
        void loadJobs();
        void loadQueued();
        void loadToday();
      } else if (ev.event === "quiet") {
        const p = payload<QuietHoursState>(ev);
        if (p?.state) setStatus((s) => (s ? { ...s, quiet: p.state } : s));
        if (p) setQueued(p.pending);
      } else if (ev.event === "send_queue") {
        const p = payload<{ count: number }>(ev);
        if (p) setQueued(p.count);
      } else if (ev.event === "jobs") {
        const p = payload<Jobs>(ev);
        if (p) setJobs(p);
      } else if (ev.event === "state") {
        const p = payload<{ state: WaState }>(ev);
        if (p) setStatus((s) => (s ? { ...s, state: p.state } : s));
        void api.status().then(setStatus, () => {});
      } else if (ev.event === "monitors") {
        void api.monitors().then(setMonitors, () => {});
        void loadNames();
      } else if (ev.event === "audit") {
        const e = payload<AuditEntry>(ev);
        if (!e) return;
        setRecent((rs) => prependRecent(rs ?? [], e, RECENT));
        if (e.action === "kill_switch" && e.result === "ok") setStatus((s) => (s ? { ...s, kill: e.detail === "on" } : s));
        if (e.action.startsWith("send_")) void loadUsage();
        if (/^(agent|project|member)\./.test(e.action)) void loadNames();
        soonToday();
      } else if (ev.event === "settings") {
        void loadUsage(); // limits may have changed
      }
    });
  }, [loadAll, loadUsage, loadNames, loadJobs, loadQueued, loadToday, soonToday]);

  // The panel is only useful while open: refresh on focus, poll the send windows while focused.
  useEffect(() => {
    if (focused) void loadAll();
  }, [focused, loadAll]);
  useEffect(() => {
    if (!focused) return;
    const h = setInterval(loadUsage, USAGE_POLL_MS);
    return () => clearInterval(h);
  }, [focused, loadUsage]);

  const names = useMemo(() => {
    const m = new Map<string, string>();
    for (const p of projects) {
      m.set(p.id, p.name);
      for (const x of p.members) if (x.display_name) m.set(x.jid, x.display_name);
    }
    for (const a of agents) m.set(a.id, a.name);
    return m;
  }, [projects, agents]);
  const active = useMemo(() => activeAgents(monitors, agents, projects), [monitors, agents, projects]);

  const setKill = async (on: boolean) => {
    setStatus((s) => (s ? { ...s, kill: on } : s));
    try {
      const r = await api.kill(on);
      setStatus((s) => (s ? { ...s, kill: r.on } : s));
    } catch {
      void api.status().then(setStatus, () => {});
    }
  };

  const actorLabel = (a: string) => (a === USER_ACTOR ? t("audit.you") : a === "anonymous" ? t("audit.anonymous") : a);
  const actionLabel = (a: string) => (i18n.exists(`audit.actions.${a}`) ? t(`audit.actions.${a}`) : a);
  const resultLabel = (r: string) => (i18n.exists(`audit.results.${r}`) ? t(`audit.results.${r}`) : r);

  const jobsText = jobsLine(jobs, t);
  const quietText = quietLine(status?.quiet, t, lang);
  const todayText = trayLine(today, t);
  const kill = status?.kill ?? false;
  const state = status?.state;

  return (
    <>
      <Header status={status} />
      <div className="tray-body">
        {!status ? (
          <VStack hAlign="center" vAlign="center" height="100%">
            <Spinner size="lg" label={t("common.loading")} />
          </VStack>
        ) : (
          <VStack gap={3}>
            {/* Agents waiting for approval come first: they time out after 10 minutes. */}
            <ConnectRequestCards requests={requests} compact />
            {state === "waiting_qr" && (
              <Banner
                status="warning"
                title={t("tray.qrTitle")}
                description={t("tray.qrBody")}
                collapsible={false}
                endContent={<Button size="sm" label={t("tray.showQr")} clickAction={() => shell.openMain("connection")} />}
              />
            )}
            {(state === "disconnected" || state === "logged_out") && (
              <Banner
                status="warning"
                title={t("tray.offlineTitle")}
                description={t("tray.offlineBody")}
                collapsible={false}
                endContent={<Button size="sm" label={t("tray.openConnection")} clickAction={() => shell.openMain("connection")} />}
              />
            )}
            {update?.available && (
              <Banner
                status="info"
                title={t("updates.trayReady", { version: update.available.version })}
                collapsible={false}
                endContent={<Button size="sm" label={t("updates.trayView")} clickAction={() => shell.openMain("updates")} />}
              />
            )}

            <div className={kill ? "tray-kill tray-kill-on" : "tray-kill"}>
              <VStack gap={1.5}>
                {/* Stopping is one click; resuming asks first. */}
                <Button
                  variant={kill ? "secondary" : "destructive"}
                  width="100%"
                  icon={<Icon icon={kill ? Play : OctagonPause} />}
                  label={kill ? t("tray.resume") : t("tray.stopSending")}
                  clickAction={() => (kill ? setConfirmResume(true) : setKill(true))}
                />
                {kill ? (
                  <VStack gap={0.5}>
                    <span className="tray-kill-title">
                      <Text weight="semibold" color="inherit">
                        {t("tray.stopped")}
                      </Text>
                    </span>
                    <Text type="supporting" color="secondary">
                      {t("tray.stoppedHint")}
                    </Text>
                  </VStack>
                ) : (
                  <Text type="supporting" color="secondary">
                    {t("tray.stopHint")}
                  </Text>
                )}
              </VStack>
            </div>

            {quietText && (
              <HStack gap={1.5} vAlign="center">
                <Icon icon={Moon} size="sm" color="warning" />
                <StackItem size="fill">
                  <Text weight="medium">{quietText}</Text>
                </StackItem>
                {queued > 0 && <Badge label={t("tray.quietQueued", { count: queued })} variant="info" />}
              </HStack>
            )}

            {todayText && (
              <HStack gap={1.5} vAlign="center">
                <Icon icon={ChartColumn} size="sm" color="accent" />
                <Text type="supporting">{todayText}</Text>
              </HStack>
            )}

            {jobsText && (
              <HStack>
                <Spinner size="sm" label={jobsText} />
              </HStack>
            )}

            <Section title={t("tray.limits")}>
              {usage ? (
                <div className="ph-usage-grid tray-quotas">
                  <UsageBar label={t("tray.limitAccount")} w={usage.account_day} />
                  <UsageBar label={t("tray.limitChat")} who={usage.chat_hour.key && names.get(usage.chat_hour.key)} w={usage.chat_hour} />
                  <UsageBar label={t("tray.limitAgentMinute")} who={usage.agent_minute.key && names.get(usage.agent_minute.key)} w={usage.agent_minute} />
                  <UsageBar label={t("tray.limitAgentHour")} who={usage.agent_hour.key && names.get(usage.agent_hour.key)} w={usage.agent_hour} />
                </div>
              ) : (
                <Spinner label={t("common.loading")} />
              )}
            </Section>

            <Section title={t("tray.active")} count={monitors.length}>
              {active.length === 0 ? (
                <Text type="supporting" color="secondary">
                  {t("tray.noActive")}
                </Text>
              ) : (
                <VStack gap={1}>
                  {active.map((a) => (
                    <HStack key={a.agent} gap={2} vAlign="center">
                      <span className="tray-fixed">
                        <Text weight="medium">{a.agent}</Text>
                      </span>
                      <StackItem size="fill">
                        <Text type="supporting" color="secondary" maxLines={1}>
                          {a.projects.join(", ")}
                        </Text>
                      </StackItem>
                    </HStack>
                  ))}
                </VStack>
              )}
            </Section>

            <Section
              title={t("tray.recent")}
              end={<Button size="sm" variant="ghost" label={t("tray.allActivity")} clickAction={() => shell.openMain("audit")} />}
            >
              {recent === null ? (
                <Spinner label={t("common.loading")} />
              ) : recent.length === 0 ? (
                <Text type="supporting" color="secondary">
                  {t("tray.noRecent")}
                </Text>
              ) : (
                <VStack gap={1}>
                  {recent.map((e) => (
                    // Agent-provided text is rendered as plain text, never HTML.
                    <HStack key={e.id} gap={2} vAlign="center">
                      <span className="tray-fixed">
                        <Text type="supporting" color="secondary" hasTabularNumbers>
                          {shortTime(e.ts, lang)}
                        </Text>
                      </span>
                      <span className="tray-fixed tray-row-icon">
                        <Icon icon={actionIcon(e.action).icon} size="sm" color={TONE_COLOR[actionIcon(e.action).tone]} />
                      </span>
                      <StackItem size="fill">
                        <Text maxLines={1}>
                          {actorLabel(e.actor)} · {actionLabel(e.action)}
                          {e.target ? ` · ${names.get(e.target) ?? e.target}` : ""}
                        </Text>
                      </StackItem>
                      {e.result === "attempt" ? (
                        // Same meaning as on the Audit page: the send was tried, delivery is unknown.
                        <Tooltip content={t("audit.attemptHint")}>
                          <span className="tray-fixed tray-attempt">
                            <Badge label={t("audit.results.attempt")} variant="info" />
                          </span>
                        </Tooltip>
                      ) : e.result === "ok" ? (
                        <span className="tray-fixed">
                          <Icon icon={resultIcon("ok").icon} size="sm" color="success" label={resultLabel(e.result)} />
                        </span>
                      ) : (
                        <span className="tray-fixed">
                          <Badge label={resultLabel(e.result)} variant={resultVariant(e.result)} />
                        </span>
                      )}
                    </HStack>
                  ))}
                </VStack>
              )}
            </Section>
          </VStack>
        )}
      </div>
      <Footer />
      <AlertDialog
        isOpen={confirmResume}
        onOpenChange={setConfirmResume}
        title={t("tray.resumeTitle")}
        description={t("tray.resumeBody")}
        actionLabel={t("tray.resume")}
        cancelLabel={t("common.cancel")}
        onAction={async () => {
          setConfirmResume(false);
          await setKill(false);
        }}
      />
    </>
  );
}

function Section({ title, count, end, children }: { title: string; count?: number; end?: React.ReactNode; children: React.ReactNode }) {
  return (
    <VStack gap={1.5}>
      <HStack gap={2} vAlign="center">
        <Heading level={4}>{title}</Heading>
        {count !== undefined && <Badge label={String(count)} variant={count > 0 ? "success" : "neutral"} />}
        <StackItem size="fill">{null}</StackItem>
        {end}
      </HStack>
      {children}
    </VStack>
  );
}
