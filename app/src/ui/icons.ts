// One place for the app's Lucide icons: what each audit action, connection state and status
// looks like. Pages pick icons from here so the same thing always has the same glyph and color.

import type { ComponentType, SVGProps } from "react";
import {
  AlarmClockOff,
  Archive,
  ArchiveRestore,
  AudioLines,
  BellRing,
  BookOpen,
  Bot,
  BotOff,
  CalendarClock,
  CheckCheck,
  CircleAlert,
  CircleCheck,
  CircleSlash,
  CircleX,
  Clock,
  Download,
  Eye,
  EyeOff,
  FileAudio,
  FileText,
  FolderPlus,
  FolderSync,
  Handshake,
  History,
  Image,
  KeyRound,
  ListChecks,
  ListX,
  Loader,
  LogIn,
  LogOut,
  MessageSquareText,
  MoonStar,
  OctagonPause,
  Plug,
  PlugZap,
  QrCode,
  RadioTower,
  RefreshCw,
  ScanEye,
  SendHorizontal,
  Settings2,
  ShieldAlert,
  ShieldCheck,
  ShieldQuestion,
  ShieldX,
  SlidersHorizontal,
  SmilePlus,
  TimerOff,
  TimerReset,
  Unplug,
  UserMinus,
  UserPlus,
  Wifi,
  WifiOff,
  type LucideIcon,
} from "lucide-react";

import type { WaState } from "../api";
import { ACTIONS } from "../pages/Audit.actions";

export type IconComponent = ComponentType<SVGProps<SVGSVGElement>> | LucideIcon;

/**
 * What a glyph means, mapped to the theme: accent (sky), success (mint), warning (amber),
 * error (coral) or secondary (neutral).
 */
export type Tone = "accent" | "success" | "warning" | "error" | "secondary";

export type ToneIcon = { icon: IconComponent; tone: Tone };

export type AuditAction = (typeof ACTIONS)[number];

/** Every audit action the sidecar writes, with its icon and color (tested: none is missing). */
export const ACTION_ICONS: Record<AuditAction, ToneIcon> = {
  hello: { icon: Handshake, tone: "accent" },
  list_projects: { icon: ListChecks, tone: "secondary" },
  open_monitor: { icon: Eye, tone: "accent" },
  wait_for_messages: { icon: RadioTower, tone: "secondary" },
  close_monitor: { icon: EyeOff, tone: "secondary" },
  get_history: { icon: History, tone: "secondary" },
  get_media: { icon: Image, tone: "secondary" },
  send_attempt: { icon: SendHorizontal, tone: "warning" },
  send_message: { icon: SendHorizontal, tone: "accent" },
  send_reaction: { icon: SmilePlus, tone: "accent" },
  send_media: { icon: Image, tone: "accent" },
  mark_read: { icon: CheckCheck, tone: "secondary" },
  auth: { icon: KeyRound, tone: "secondary" },
  connect: { icon: Plug, tone: "success" },
  logout: { icon: LogOut, tone: "error" },
  risk_ack: { icon: ShieldCheck, tone: "secondary" },
  kill_switch: { icon: OctagonPause, tone: "error" },
  "project.create": { icon: FolderPlus, tone: "success" },
  "project.archive": { icon: Archive, tone: "secondary" },
  "project.unarchive": { icon: ArchiveRestore, tone: "secondary" },
  "member.add": { icon: UserPlus, tone: "success" },
  "member.remove": { icon: UserMinus, tone: "error" },
  "agent.create": { icon: Bot, tone: "success" },
  "agent.revoke": { icon: BotOff, tone: "error" },
  "connect.request": { icon: ShieldQuestion, tone: "warning" },
  "connect.approve": { icon: ShieldCheck, tone: "success" },
  "connect.deny": { icon: ShieldX, tone: "error" },
  "connect.expire": { icon: TimerOff, tone: "secondary" },
  "oauth.register": { icon: LogIn, tone: "accent" },
  "oauth.token": { icon: KeyRound, tone: "secondary" },
  "oauth.refresh": { icon: RefreshCw, tone: "secondary" },
  "settings.update": { icon: Settings2, tone: "secondary" },
  "transcribe.run": { icon: AudioLines, tone: "accent" },
  get_transcript: { icon: FileText, tone: "secondary" },
  transcribe: { icon: FileAudio, tone: "accent" },
  "extension.update": { icon: SlidersHorizontal, tone: "secondary" },
  "extension.model_download": { icon: Download, tone: "secondary" },
  "extension.test": { icon: ScanEye, tone: "secondary" },
  "settings.privacy": { icon: EyeOff, tone: "secondary" },
  "settings.alerts": { icon: BellRing, tone: "secondary" },
  "keyword.alert": { icon: BellRing, tone: "warning" },
  fetch_history: { icon: FolderSync, tone: "secondary" },
  "fetch_history.result": { icon: BookOpen, tone: "secondary" },
  "settings.quiet": { icon: MoonStar, tone: "secondary" },
  "agent.expiry": { icon: CalendarClock, tone: "secondary" },
  "agent.expire": { icon: TimerOff, tone: "warning" },
  "agent.projects": { icon: FolderSync, tone: "secondary" },
  "settings.report": { icon: Settings2, tone: "secondary" },
  "queue.add": { icon: Clock, tone: "warning" },
  "queue.sent": { icon: SendHorizontal, tone: "success" },
  "queue.cancel": { icon: ListX, tone: "secondary" },
  "queue.expire": { icon: AlarmClockOff, tone: "warning" },
  "queue.fail": { icon: CircleAlert, tone: "error" },
  "client.connect": { icon: PlugZap, tone: "success" },
  "client.disconnect": { icon: Unplug, tone: "secondary" },
};

const UNKNOWN_ACTION: ToneIcon = { icon: MessageSquareText, tone: "secondary" };

/** The icon for an audit action; unknown actions (a newer sidecar) get a neutral glyph. */
export function actionIcon(action: string): ToneIcon {
  return (ACTION_ICONS as Record<string, ToneIcon>)[action] ?? UNKNOWN_ACTION;
}

/** Audit results (ok, denied, error, …). */
export const RESULT_ICONS: Record<string, ToneIcon> = {
  ok: { icon: CircleCheck, tone: "success" },
  denied: { icon: ShieldAlert, tone: "warning" },
  error: { icon: CircleX, tone: "error" },
  reuse: { icon: CircleX, tone: "error" },
  attempt: { icon: Loader, tone: "accent" },
  queued: { icon: Clock, tone: "accent" },
  expired: { icon: TimerOff, tone: "warning" },
  cancelled: { icon: CircleSlash, tone: "secondary" },
};

export function resultIcon(result: string): ToneIcon {
  return RESULT_ICONS[result] ?? { icon: CircleSlash, tone: "secondary" };
}

/** WhatsApp link states. */
export const STATE_ICONS: Record<WaState | "unknown", ToneIcon> = {
  connected: { icon: Wifi, tone: "success" },
  connecting: { icon: PlugZap, tone: "accent" },
  waiting_qr: { icon: QrCode, tone: "warning" },
  disconnected: { icon: WifiOff, tone: "error" },
  logged_out: { icon: LogOut, tone: "error" },
  unknown: { icon: CircleSlash, tone: "secondary" },
};

/** Other statuses the UI shows with a badge or a line. */
export const STATUS_ICONS = {
  kill: { icon: OctagonPause, tone: "error" },
  quiet: { icon: MoonStar, tone: "warning" },
  expired: { icon: TimerOff, tone: "error" },
  expiring: { icon: TimerReset, tone: "warning" },
  pending: { icon: ShieldQuestion, tone: "warning" },
} as const satisfies Record<string, ToneIcon>;
