// "Connect an agent": the AI apps found on this computer, each added to Pigeonhole with one
// click (the sidecar edits the app's MCP settings; no token is written). The app then asks
// for approval when it first connects. The copy-a-prompt setup for every client stays under
// a disclosure for apps not listed and for people who prefer the terminal.

import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { HStack, VStack } from "@astryxdesign/core/Layout";
import { Card } from "@astryxdesign/core/Card";
import { Text } from "@astryxdesign/core/Text";
import { Button } from "@astryxdesign/core/Button";
import { IconButton } from "@astryxdesign/core/IconButton";
import { Icon } from "@astryxdesign/core/Icon";
import { Badge } from "@astryxdesign/core/Badge";
import { Banner } from "@astryxdesign/core/Banner";
import { Collapsible } from "@astryxdesign/core/Collapsible";
import { TabList, Tab } from "@astryxdesign/core/TabList";
import { Spinner } from "@astryxdesign/core/Spinner";
import { AppWindow, RefreshCw, SquareCode, SquareTerminal } from "lucide-react";

import { api, controlInfo, type Agent, type AIClient, type ClientResult, type ClientState } from "../api";
import { CLIENTS, agentsForClient, clientActions, clientErrorText, clientHintKey, clientSetup, sortClients, type ClientAction, type ClientKind } from "../connect";
import { ToneIcon } from "../ui/ToneIcon";
import type { IconComponent, Tone } from "../ui/icons";
import { errorText } from "../util";
import { Snippet } from "./common";

const PROMPT_KEY: Record<Exclude<ClientKind, "claude-desktop">, string> = {
  "claude-code": "connect.prompts.claudeCode",
  codex: "connect.prompts.codex",
  opencode: "connect.prompts.opencode",
  other: "connect.prompts.other",
};

// Generic glyphs only: no third-party logos.
const CLIENT_ICON: Record<string, IconComponent> = {
  "claude-code": SquareTerminal,
  codex: SquareTerminal,
  opencode: SquareTerminal,
  "claude-desktop": AppWindow,
  cursor: SquareCode,
};

const STATE_BADGE: Record<ClientState, { variant: "neutral" | "success" | "warning" | "error" | "info"; tone: Tone }> = {
  not_installed: { variant: "neutral", tone: "secondary" },
  ready: { variant: "info", tone: "accent" },
  connected: { variant: "success", tone: "success" },
  outdated: { variant: "warning", tone: "warning" },
  conflict: { variant: "warning", tone: "warning" },
  error: { variant: "error", tone: "error" },
};

export function ConnectAgent() {
  const { t } = useTranslation();
  return (
    <VStack gap={3}>
      <Text as="p" display="block" color="secondary">
        {t("connect.clients.lead")}
      </Text>
      <ClientList />
      <Collapsible defaultIsOpen={false} trigger={<Text weight="medium">{t("connect.clients.manual")}</Text>}>
        <VStack gap={3} paddingBlockStart={2}>
          <Text type="supporting" color="secondary">
            {t("connect.clients.manualHint")}
          </Text>
          <ManualSetup />
        </VStack>
      </Collapsible>
    </VStack>
  );
}

type Done = { id: string; result: ClientResult; removed: boolean };

/** After a Remove: agents connected through that client, offered for revocation (never revoked silently). */
type Offer = { id: string; agents: Agent[]; busy: boolean; done: boolean; error: string };

function ClientList() {
  const { t } = useTranslation();
  const [clients, setClients] = useState<AIClient[] | null>(null);
  const [loadError, setLoadError] = useState("");
  const [busy, setBusy] = useState<string | null>(null);
  const [done, setDone] = useState<Done | null>(null);
  const [failed, setFailed] = useState<{ id: string; text: string } | null>(null);
  const [confirming, setConfirming] = useState<string | null>(null);
  const [offer, setOffer] = useState<Offer | null>(null);

  const load = useCallback(async () => {
    try {
      const v = await api.clients();
      setClients(sortClients(v.clients));
      setLoadError("");
    } catch (e) {
      setLoadError(e instanceof Error ? e.message : String(e));
      setClients((cs) => cs ?? []);
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);

  const run = async (c: AIClient, action: ClientAction) => {
    setBusy(c.id);
    setFailed(null);
    setDone(null);
    setConfirming(null);
    setOffer(null);
    try {
      const result = action === "remove" ? await api.disconnectClient(c.id) : await api.connectClient(c.id, action === "replace");
      setDone({ id: c.id, result, removed: action === "remove" });
      if (action === "remove") {
        // The config entry is gone, but the agent it connected keeps its grant until revoked.
        const linked = agentsForClient(await api.agents().catch((): Agent[] => []), c);
        if (linked.length > 0) setOffer({ id: c.id, agents: linked, busy: false, done: false, error: "" });
      }
    } catch (e) {
      setFailed({ id: c.id, text: clientErrorText(e, c, t) });
    } finally {
      setBusy(null);
      await load();
    }
  };

  const revokeLinked = async () => {
    if (!offer) return;
    setOffer({ ...offer, busy: true, error: "" });
    const left: Agent[] = [];
    let error = "";
    for (const a of offer.agents) {
      try {
        await api.revokeAgent(a.id);
      } catch (e) {
        left.push(a);
        error = errorText(e, t);
      }
    }
    setOffer({ ...offer, agents: left.length ? left : offer.agents, busy: false, done: left.length === 0, error });
  };

  if (!clients) return <Spinner label={t("connect.clients.detecting")} />;
  return (
    <VStack gap={2}>
      <HStack hAlign="end">
        <IconButton icon={<Icon icon={RefreshCw} />} label={t("connect.clients.refresh")} variant="ghost" size="sm" onClick={() => void load()} />
      </HStack>
      {loadError && <Banner status="error" title={t("errors.server", { message: loadError })} collapsible={false} />}
      {clients.map((c) => (
        <ClientRow
          key={c.id}
          client={c}
          busy={busy === c.id}
          disabled={busy !== null}
          done={done?.id === c.id ? done : null}
          failed={failed?.id === c.id ? failed.text : ""}
          confirming={confirming === c.id}
          offer={offer?.id === c.id ? offer : null}
          onRevoke={() => void revokeLinked()}
          onDismissOffer={() => setOffer(null)}
          onAction={(a) => (a === "replace" && confirming !== c.id ? setConfirming(c.id) : void run(c, a))}
          onCancel={() => setConfirming(null)}
        />
      ))}
    </VStack>
  );
}

function ClientRow({
  client: c,
  busy,
  disabled,
  done,
  failed,
  confirming,
  offer,
  onRevoke,
  onDismissOffer,
  onAction,
  onCancel,
}: {
  client: AIClient;
  busy: boolean;
  disabled: boolean;
  done: Done | null;
  failed: string;
  confirming: boolean;
  offer: Offer | null;
  onRevoke: () => void;
  onDismissOffer: () => void;
  onAction: (a: ClientAction) => void;
  onCancel: () => void;
}) {
  const { t } = useTranslation();
  const badge = STATE_BADGE[c.state] ?? STATE_BADGE.error;
  const actions = clientActions(c);
  const hint = clientHintKey(c.id);
  const label = (a: ClientAction) => t(`connect.clients.${a}`);
  return (
    <Card>
      <VStack gap={2}>
        {/* icon | title, state and path (one line, ellipsized) | actions: the same for every client. */}
        <div className="ph-client-row">
          <ToneIcon icon={CLIENT_ICON[c.id] ?? SquareTerminal} tone={badge.tone} />
          <div className="ph-client-main">
            <VStack gap={0.5}>
              <HStack gap={2} vAlign="center" wrap="wrap">
                <Text weight="medium">{c.name}</Text>
                <Badge variant={badge.variant} label={t(`connect.clients.state.${c.state}`)} />
              </HStack>
              {c.state !== "not_installed" && (
                <div className="ph-client-path" title={c.config_path}>
                  <Text type="supporting" color="secondary" maxLines={1} hasTruncateTooltip={false}>
                    {`${t(`connect.clients.via.${c.transport}`)} · ${c.config_path}`}
                  </Text>
                </div>
              )}
              {c.existing && (c.state === "conflict" || c.state === "outdated") && (
                <Text type="supporting" color="secondary" maxLines={1}>
                  {t("connect.clients.existing", { value: c.existing })}
                </Text>
              )}
              {c.state === "error" && c.error && (
                <Text type="supporting" color="secondary" maxLines={2}>
                  {c.error}
                </Text>
              )}
            </VStack>
          </div>
          <HStack gap={1} vAlign="center" hAlign="end">
            {busy ? (
              <Spinner size="sm" label={t("common.loading")} />
            ) : (
              actions.map((a, i) => (
                <Button
                  key={a}
                  size="sm"
                  variant={i === 0 && a !== "remove" ? "primary" : "secondary"}
                  label={label(a)}
                  isDisabled={disabled}
                  onClick={() => onAction(a)}
                />
              ))
            )}
          </HStack>
        </div>
        {confirming && (
          <Banner
            status="warning"
            title={t("connect.clients.replaceTitle", { client: c.name })}
            description={t("connect.clients.replaceBody", { client: c.name, existing: c.existing ?? "" })}
            collapsible={false}
            endContent={
              <HStack gap={1}>
                <Button size="sm" variant="ghost" label={t("common.cancel")} onClick={onCancel} />
                <Button size="sm" variant="primary" label={t("connect.clients.replace")} onClick={() => onAction("replace")} />
              </HStack>
            }
          />
        )}
        {failed && <Banner status="error" title={failed} collapsible={false} />}
        {done && (
          <Banner
            status="success"
            title={done.removed ? t("connect.clients.removed", { client: c.name }) : t("connect.clients.added", { client: c.name })}
            description={
              <VStack gap={1}>
                {!done.removed && hint && <Text>{t(hint)}</Text>}
                {done.result.backup && (
                  <Text type="supporting" color="secondary">
                    {t("connect.clients.backup", { path: done.result.backup })}
                  </Text>
                )}
              </VStack>
            }
            collapsible={false}
          />
        )}
        {offer &&
          (offer.done ? (
            <Banner
              status="success"
              title={t("connect.clients.revokedLinked", { count: offer.agents.length, names: quotedNames(offer.agents) })}
              collapsible={false}
            />
          ) : (
            <Banner
              status="warning"
              title={t("connect.clients.revokeOffer", { count: offer.agents.length })}
              description={
                <VStack gap={1}>
                  <Text>{t("connect.clients.revokeOfferBody", { count: offer.agents.length, names: quotedNames(offer.agents), client: c.name })}</Text>
                  {offer.error && (
                    <Text type="supporting" color="secondary">
                      {offer.error}
                    </Text>
                  )}
                  {/* Below the text, not beside it: the dialog can be narrow. */}
                  <HStack gap={1} hAlign="end">
                    <Button size="sm" variant="ghost" label={t("connect.clients.keepAccess")} isDisabled={offer.busy} onClick={onDismissOffer} />
                    <Button size="sm" variant="primary" label={t("connect.clients.revokeLinked")} isLoading={offer.busy} onClick={onRevoke} />
                  </HStack>
                </VStack>
              }
              collapsible={false}
            />
          ))}
      </VStack>
    </Card>
  );
}

/** Agent names as the owner typed them, quoted so a name like "Claude Desktop" reads as a name. */
function quotedNames(agents: Agent[]): string {
  return agents.map((a) => `“${a.name}”`).join(", ");
}

/** The terminal setup: one prompt per client, or the Claude Desktop config snippet. */
function ManualSetup() {
  const { t } = useTranslation();
  const [kind, setKind] = useState<ClientKind>("claude-code");
  const [info, setInfo] = useState<{ url: string; bridge: string } | null>(null);
  useEffect(() => {
    let live = true;
    void controlInfo().then((i) => live && setInfo({ url: `http://127.0.0.1:${i.mcp_port}/mcp`, bridge: i.bridge_path }));
    return () => {
      live = false;
    };
  }, []);
  const setup = info ? clientSetup(kind, info.url, info.bridge) : null;
  return (
    <VStack gap={3}>
      <Text as="p" display="block" color="secondary">
        {t("connect.lead")}
      </Text>
      <TabList value={kind} onChange={(v) => setKind(v as ClientKind)} hasDivider aria-label={t("connect.pickClient")}>
        {CLIENTS.map((c) => (
          <Tab key={c.kind} value={c.kind} label={c.kind === "other" ? t("connect.other") : c.label} />
        ))}
      </TabList>
      {/* No guessed port or path: a wrong one would fail silently in the client. */}
      {!info || !setup ? (
        <Spinner label={t("common.loading")} />
      ) : kind === "claude-desktop" ? (
        <VStack gap={2}>
          <Text type="supporting" color="secondary">
            {t("connect.desktopHint")}
          </Text>
          <Snippet code={setup.config ?? ""} title="claude_desktop_config.json" copyLabel={t("common.copy")} size="sm" />
        </VStack>
      ) : (
        <VStack gap={2}>
          <Text type="supporting" color="secondary">
            {t("connect.promptHint")}
          </Text>
          <Snippet
            code={t(PROMPT_KEY[kind], { add: setup.commands[0] ?? "", login: setup.commands[1] ?? "", url: info.url })}
            title={t("connect.prompt")}
            copyLabel={t("connect.copyPrompt")}
            size="sm"
          />
        </VStack>
      )}
    </VStack>
  );
}
