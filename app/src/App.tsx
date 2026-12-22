import { createContext, lazy, Suspense, useCallback, useContext, useEffect, useState, type ComponentType } from "react";
import { useTranslation } from "react-i18next";
import { listen } from "@tauri-apps/api/event";
import { Layout, LayoutContent, LayoutHeader, LayoutPanel, HStack, VStack, StackItem } from "@astryxdesign/core/Layout";
import { List, ListItem } from "@astryxdesign/core/List";
import { Heading, Text } from "@astryxdesign/core/Text";
import { Icon } from "@astryxdesign/core/Icon";
import { Banner } from "@astryxdesign/core/Banner";
import { Button } from "@astryxdesign/core/Button";
import { Spinner } from "@astryxdesign/core/Spinner";
import { Badge } from "@astryxdesign/core/Badge";
import { Bot, ChartColumn, FolderKanban, Link2, Puzzle, Radar, ScrollText, Settings2 } from "lucide-react";

import { api, type Status, type WaState } from "./api";
import { payload, subscribe } from "./events";
import { ConnectionDot } from "./components/common";
import { ConnectRequestCards } from "./components/ConnectRequests";
import { useConnectRequests } from "./connect";
import Onboarding, { onboardingDone } from "./pages/Onboarding";
import { ToneIcon } from "./ui/ToneIcon";
import { PageSkeleton } from "./ui/PageSkeleton";

// Pages load on first visit; this keeps the startup chunk small.
const Connection = lazy(() => import("./pages/Connection"));
const Projects = lazy(() => import("./pages/Projects"));
const Agents = lazy(() => import("./pages/Agents"));
const Audit = lazy(() => import("./pages/Audit"));
const Report = lazy(() => import("./pages/Report"));
const Monitors = lazy(() => import("./pages/Monitors"));
const Settings = lazy(() => import("./pages/Settings"));
const Extensions = lazy(() => import("./pages/Extensions"));

export type Page = "connection" | "projects" | "agents" | "audit" | "report" | "monitors" | "settings" | "extensions";

interface AppValue {
  status: Status;
  refreshStatus: () => Promise<void>;
  go: (p: Page) => void;
  restartOnboarding: () => void;
}

const AppCtx = createContext<AppValue | null>(null);

export function useApp(): AppValue {
  const v = useContext(AppCtx);
  if (!v) throw new Error("useApp outside App");
  return v;
}

const NAV: { page: Page; icon: ComponentType }[] = [
  { page: "connection", icon: Link2 },
  { page: "projects", icon: FolderKanban },
  { page: "agents", icon: Bot },
  { page: "audit", icon: ScrollText },
  { page: "report", icon: ChartColumn },
  { page: "monitors", icon: Radar },
  { page: "settings", icon: Settings2 },
  { page: "extensions", icon: Puzzle },
];

const NAV_ICON = Object.fromEntries(NAV.map((n) => [n.page, n.icon])) as Record<Page, ComponentType>;

const PAGES: Record<Page, ComponentType> = {
  connection: Connection,
  projects: Projects,
  agents: Agents,
  audit: Audit,
  report: Report,
  monitors: Monitors,
  settings: Settings,
  extensions: Extensions,
};

function initialPage(): Page {
  const h = location.hash.replace(/^#/, "");
  return (NAV.some((n) => n.page === h) ? h : "projects") as Page;
}

export default function App() {
  const { t } = useTranslation();
  const [status, setStatus] = useState<Status | null>(null);
  const [page, setPage] = useState<Page>(initialPage);
  const [onboarding, setOnboarding] = useState<boolean>(() => !onboardingDone() || location.hash === "#onboarding");
  const requests = useConnectRequests();

  const refreshStatus = useCallback(async () => {
    try {
      setStatus(await api.status());
    } catch {
      // the event stream's `open` triggers another try once the sidecar is back
    }
  }, []);

  useEffect(() => {
    void refreshStatus();
    return subscribe((ev) => {
      if (ev.event === "open") {
        void refreshStatus();
      } else if (ev.event === "state") {
        const p = payload<{ state: WaState }>(ev);
        if (p) {
          setStatus((s) => (s ? { ...s, state: p.state } : s));
          void refreshStatus();
        }
      } else if (ev.event === "monitors") {
        const p = payload<{ count: number }>(ev);
        if (p) setStatus((s) => (s ? { ...s, monitors: p.count } : s));
      } else if (ev.event === "audit") {
        const p = payload<{ action: string; result: string; detail: string }>(ev);
        if (p?.action === "kill_switch" && p.result === "ok") setStatus((s) => (s ? { ...s, kill: p.detail === "on" } : s));
      }
    });
  }, [refreshStatus]);

  const go = useCallback((p: Page) => {
    setPage(p);
    history.replaceState(null, "", `#${p}`);
  }, []);

  // The menu-bar popover opens the window on a given page (Rust emits "navigate").
  useEffect(() => {
    const un = listen<string>("navigate", (e) => {
      if (NAV.some((n) => n.page === e.payload)) go(e.payload as Page);
    });
    return () => {
      void un.then((f) => f());
    };
  }, [go]);

  if (!status) {
    return (
      <Layout
        content={
          <LayoutContent>
            <VStack hAlign="center" vAlign="center" height="100%">
              <Spinner size="xl" label={t("app.starting")} />
            </VStack>
          </LayoutContent>
        }
      />
    );
  }

  const value: AppValue = { status, refreshStatus, go, restartOnboarding: () => setOnboarding(true) };

  if (onboarding || !status.risk_ack) {
    return (
      <AppCtx.Provider value={value}>
        <Onboarding onDone={() => setOnboarding(false)} />
      </AppCtx.Provider>
    );
  }

  const PageComponent = PAGES[page];
  return (
    <AppCtx.Provider value={value}>
      <Layout
        height="fill"
        start={
          <LayoutPanel hasDivider width={200} padding={2} label={t("app.navigation")}>
            <VStack gap={4} height="100%">
              <HStack gap={2} vAlign="center" paddingInline={2} paddingBlockStart={1}>
                <img src="/logo.png" width={28} height={28} alt="" />
                <Heading level={2}>Pigeonhole</Heading>
              </HStack>
              <List density="balanced">
                {NAV.map((n) => (
                  <ListItem
                    key={n.page}
                    label={t(`nav.${n.page}`)}
                    startContent={<Icon icon={n.icon} size="sm" />}
                    endContent={
                      n.page === "monitors" && status.monitors > 0 ? (
                        <Badge label={String(status.monitors)} variant="info" />
                      ) : n.page === "agents" && requests.length > 0 ? (
                        <Badge label={String(requests.length)} variant="orange" />
                      ) : undefined
                    }
                    isSelected={page === n.page}
                    aria-current={page === n.page ? "page" : undefined}
                    onClick={() => go(n.page)}
                  />
                ))}
              </List>
              <StackItem size="fill">{null}</StackItem>
              <VStack gap={1} paddingInline={2} paddingBlockEnd={1}>
                <ConnectionDot state={status.state} />
                {status.phone && (
                  <Text type="supporting" color="secondary">
                    {status.phone}
                  </Text>
                )}
              </VStack>
            </VStack>
          </LayoutPanel>
        }
        content={
          <Layout
            height="fill"
            header={
              <LayoutHeader hasDivider padding={3}>
                <HStack vAlign="center" gap={3}>
                  <ToneIcon icon={NAV_ICON[page]} tone="accent" size="md" />
                  <VStack gap={0}>
                    <Heading level={1}>{t(`nav.${page}`)}</Heading>
                    <Text type="supporting" color="secondary">
                      {t(`pageHint.${page}`)}
                    </Text>
                  </VStack>
                </HStack>
              </LayoutHeader>
            }
            content={
              <LayoutContent role="main" padding={4} className="ph-main">
                <VStack gap={4}>
                  {status.kill && (
                    <Banner
                      status="error"
                      title={t("kill.bannerTitle")}
                      description={t("kill.bannerBody")}
                      collapsible={false}
                      endContent={
                        <Button
                          label={t("kill.resume")}
                          clickAction={async () => {
                            await api.kill(false);
                            await refreshStatus();
                          }}
                        />
                      }
                    />
                  )}
                  {status.state !== "connected" && page !== "connection" && (
                    <Banner
                      status="warning"
                      title={t("app.notConnectedTitle")}
                      description={t("app.notConnectedBody")}
                      collapsible={false}
                      endContent={<Button label={t("app.openConnection")} onClick={() => go("connection")} />}
                    />
                  )}
                  {/* Agents lists pending requests itself. */}
                  {page !== "agents" && <ConnectRequestCards requests={requests} />}
                  <Suspense fallback={<PageSkeleton />}>
                    <PageComponent />
                  </Suspense>
                </VStack>
              </LayoutContent>
            }
          />
        }
      />
    </AppCtx.Provider>
  );
}
