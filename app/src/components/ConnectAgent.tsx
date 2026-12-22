// "Connect an agent": pick the client, copy one prompt into the agent's chat, approve the
// request when it arrives. No token is shown. Claude Desktop gets a config snippet for the
// stdio bridge instead (it cannot reach a local URL).

import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { VStack } from "@astryxdesign/core/Layout";
import { Text } from "@astryxdesign/core/Text";
import { TabList, Tab } from "@astryxdesign/core/TabList";
import { Spinner } from "@astryxdesign/core/Spinner";

import { controlInfo } from "../api";
import { CLIENTS, clientSetup, type ClientKind } from "../connect";
import { Snippet } from "./common";

const PROMPT_KEY: Record<Exclude<ClientKind, "claude-desktop">, string> = {
  "claude-code": "connect.prompts.claudeCode",
  codex: "connect.prompts.codex",
  opencode: "connect.prompts.opencode",
  other: "connect.prompts.other",
};

export function ConnectAgent() {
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
