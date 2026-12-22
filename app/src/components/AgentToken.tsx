import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Banner } from "@astryxdesign/core/Banner";
import { TabList, Tab } from "@astryxdesign/core/TabList";
import { Text } from "@astryxdesign/core/Text";
import { VStack } from "@astryxdesign/core/Layout";
import { Spinner } from "@astryxdesign/core/Spinner";

import { DEMO, DEMO_TOKEN, controlInfo } from "../api";
import { Snippet } from "./common";

export function snippets(token: string, mcpPort: number, bridgePath: string) {
  const url = `http://127.0.0.1:${mcpPort}/mcp`;
  return {
    url,
    claudeCode: `claude mcp add --transport http pigeonhole ${url} --header "Authorization: Bearer ${token}"`,
    claudeDesktop: JSON.stringify(
      { mcpServers: { pigeonhole: { command: bridgePath, args: ["mcp-stdio"], env: { PIGEONHOLE_AGENT_TOKEN: token } } } },
      null,
      2,
    ),
    http: JSON.stringify(
      { mcpServers: { pigeonhole: { type: "http", url, headers: { Authorization: `Bearer ${token}` } } } },
      null,
      2,
    ),
  };
}

/** The new agent's token, shown once, with ready-to-paste client configurations. */
export function AgentToken({ token: realToken }: { token: string }) {
  const { t } = useTranslation();
  // Screenshot builds never show a token that works, not even one for the demo home.
  const token = DEMO ? DEMO_TOKEN : realToken;
  const [tab, setTab] = useState("claude-code");
  const [info, setInfo] = useState<{ mcp_port: number; bridge_path: string } | null>(null);
  useEffect(() => {
    let live = true;
    void controlInfo().then((i) => live && setInfo({ mcp_port: i.mcp_port, bridge_path: i.bridge_path }));
    return () => {
      live = false;
    };
  }, []);
  // No guessed port or path: a snippet with a wrong port would silently fail in the client.
  const s = info ? snippets(token, info.mcp_port, info.bridge_path) : null;
  return (
    <VStack gap={3}>
      <Banner status="warning" title={t("agents.token.once")} description={t("agents.token.onceHint")} collapsible={false} />
      <Snippet code={token} title={t("agents.token.label")} copyLabel={t("agents.token.copyToken")} size="sm" />
      <TabList value={tab} onChange={setTab} hasDivider>
        <Tab value="claude-code" label="Claude Code" />
        <Tab value="claude-desktop" label="Claude Desktop" />
        <Tab value="http" label={t("agents.token.otherClients")} />
      </TabList>
      {!s && <Spinner label={t("common.loading")} />}
      {s && tab === "claude-code" && (
        <VStack gap={2}>
          <Text type="supporting" color="secondary">{t("agents.token.claudeCodeHint")}</Text>
          <Snippet code={s.claudeCode} title={t("agents.token.terminal")} copyLabel={t("common.copy")} size="sm" />
        </VStack>
      )}
      {s && tab === "claude-desktop" && (
        <VStack gap={2}>
          <Text type="supporting" color="secondary">{t("agents.token.claudeDesktopHint")}</Text>
          <Snippet code={s.claudeDesktop} title="claude_desktop_config.json" copyLabel={t("common.copy")} size="sm" />
        </VStack>
      )}
      {s && tab === "http" && (
        <VStack gap={2}>
          <Text type="supporting" color="secondary">{t("agents.token.httpHint", { url: s.url })}</Text>
          <Snippet code={s.http} title={t("agents.token.httpTitle")} copyLabel={t("common.copy")} size="sm" />
        </VStack>
      )}
    </VStack>
  );
}
