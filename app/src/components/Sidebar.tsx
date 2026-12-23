// The main window's sidebar: brand, navigation in three groups, pending counts, and a status
// card with the WhatsApp link and the kill switch. Below 720 px it shows icons only.

import { useState, type ComponentType } from "react";
import { useTranslation } from "react-i18next";
import { Icon } from "@astryxdesign/core/Icon";
import { Tooltip } from "@astryxdesign/core/Tooltip";
import { StatusDot } from "@astryxdesign/core/StatusDot";
import { AlertDialog } from "@astryxdesign/core/AlertDialog";
import { useToast } from "@astryxdesign/core/Toast";
import { Bot, ChartColumn, FolderKanban, Link2, OctagonPause, Play, Puzzle, Radar, ScrollText, Settings2, Download } from "lucide-react";

import { api, type Status } from "../api";
import { stateVariant } from "./common";
import { errorText } from "../util";
import type { Page } from "../App";

export interface NavItem {
  page: Page;
  icon: ComponentType;
}

export const NAV_GROUPS: { id: "overview" | "access" | "setup"; items: NavItem[] }[] = [
  {
    id: "overview",
    items: [
      { page: "connection", icon: Link2 },
      { page: "report", icon: ChartColumn },
      { page: "audit", icon: ScrollText },
    ],
  },
  {
    id: "access",
    items: [
      { page: "projects", icon: FolderKanban },
      { page: "agents", icon: Bot },
      { page: "monitors", icon: Radar },
    ],
  },
  {
    id: "setup",
    items: [
      { page: "settings", icon: Settings2 },
      { page: "extensions", icon: Puzzle },
      { page: "updates", icon: Download },
    ],
  },
];

export const NAV: NavItem[] = NAV_GROUPS.flatMap((g) => g.items);

/** What a count badge means: something waiting for the owner (amber) or just a number (sky). */
type Tone = "attention" | "info";

export function Sidebar({
  page,
  go,
  status,
  pending,
  updateReady,
  compact,
  onStatusChange,
}: {
  page: Page;
  go: (p: Page) => void;
  status: Status;
  /** Connection requests waiting for approval. */
  pending: number;
  /** A newer version is available (Updates shows a badge). */
  updateReady: boolean;
  compact: boolean;
  onStatusChange: () => Promise<void>;
}) {
  const { t } = useTranslation();
  const count = (p: Page): [number, Tone] => (p === "agents" ? [pending, "attention"] : p === "monitors" ? [status.monitors, "info"] : p === "updates" ? [updateReady ? 1 : 0, "attention"] : [0, "info"]);

  return (
    <nav className="ph-sb" data-compact={compact || undefined} aria-label={t("app.navigation")}>
      <div className="ph-sb-brand">
        <img src="/logo.png" width={28} height={28} alt={compact ? "Pigeonhole" : ""} className="ph-sb-logo" />
        {!compact && <span className="ph-sb-name">Pigeonhole</span>}
      </div>
      <div className="ph-sb-groups">
        {NAV_GROUPS.map((g) => (
          <div key={g.id} className="ph-sb-group" role="group" aria-labelledby={`ph-sb-${g.id}`}>
            <div id={`ph-sb-${g.id}`} className={compact ? "ph-sr-only" : "ph-sb-heading"}>
              {t(`navGroup.${g.id}`)}
            </div>
            <ul className="ph-sb-list">
              {g.items.map((n) => {
                const label = t(`nav.${n.page}`);
                const [c, tone] = count(n.page);
                const active = page === n.page;
                const item = (
                  <button
                    type="button"
                    className="ph-sb-item"
                    data-active={active || undefined}
                    aria-current={active ? "page" : undefined}
                    aria-label={compact ? (c > 0 ? `${label} (${c})` : label) : undefined}
                    onClick={() => go(n.page)}
                  >
                    <span className="ph-sb-icon">
                      <Icon icon={n.icon} size="sm" />
                      {compact && c > 0 && <span className="ph-sb-dot" data-tone={tone} />}
                    </span>
                    {!compact && <span className="ph-sb-label">{label}</span>}
                    {!compact && c > 0 && (
                      <span className="ph-sb-count" data-tone={tone}>
                        {c > 99 ? "99+" : c}
                      </span>
                    )}
                  </button>
                );
                return (
                  <li key={n.page}>
                    {compact ? (
                      <Tooltip content={c > 0 ? `${label} · ${c}` : label} placement="end">
                        {item}
                      </Tooltip>
                    ) : (
                      item
                    )}
                  </li>
                );
              })}
            </ul>
          </div>
        ))}
      </div>
      <StatusCard status={status} compact={compact} go={go} onChange={onStatusChange} />
    </nav>
  );
}

/** WhatsApp link state (opens Connection) and a shortcut for the kill switch. */
function StatusCard({ status, compact, go, onChange }: { status: Status; compact: boolean; go: (p: Page) => void; onChange: () => Promise<void> }) {
  const { t } = useTranslation();
  const toast = useToast();
  const [confirmResume, setConfirmResume] = useState(false);
  const connected = status.state === "connected";
  const stateText = t(`state.${status.state ?? "unknown"}`);
  const dot = <StatusDot variant={stateVariant(status.state)} label={stateText} isPulsing={status.state === "connecting"} />;

  const setKill = async (on: boolean) => {
    try {
      await api.kill(on);
    } catch (e) {
      toast({ body: errorText(e, t), type: "error" });
    }
    await onChange();
  };

  const killButton = status.kill ? (
    <button
      type="button"
      className="ph-sb-kill"
      data-on
      aria-label={compact ? `${t("tray.stopped")}. ${t("tray.resume")}` : undefined}
      onClick={() => setConfirmResume(true)}
    >
      <Icon icon={Play} size="xsm" />
      {!compact && <span>{t("sidebar.resume")}</span>}
    </button>
  ) : (
    <button type="button" className="ph-sb-kill" aria-label={compact ? t("tray.stopSending") : undefined} onClick={() => void setKill(true)}>
      <Icon icon={OctagonPause} size="xsm" />
      {!compact && <span>{t("sidebar.stop")}</span>}
    </button>
  );

  return (
    <div className="ph-sb-status" data-kill={status.kill || undefined}>
      {compact ? (
        <>
          <Tooltip content={stateText} placement="end">
            <button type="button" className="ph-sb-wa" aria-label={`WhatsApp: ${stateText}`} onClick={() => go("connection")}>
              {dot}
            </button>
          </Tooltip>
          <Tooltip content={status.kill ? t("tray.stopped") : t("tray.stopSending")} placement="end">
            {killButton}
          </Tooltip>
        </>
      ) : (
        <>
          <button type="button" className="ph-sb-wa" onClick={() => go("connection")}>
            {dot}
            <span className="ph-sb-wa-text">
              <span className="ph-sb-wa-title">{connected ? t("sidebar.waConnected") : t("sidebar.waNot", { state: stateText })}</span>
              {status.phone && <span className="ph-sb-wa-sub">{status.phone}</span>}
            </span>
          </button>
          <div className="ph-sb-killrow">
            <span className="ph-sb-killtext">{status.kill ? t("sidebar.stopped") : t("sidebar.sendingOn")}</span>
            {killButton}
          </div>
        </>
      )}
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
    </div>
  );
}
