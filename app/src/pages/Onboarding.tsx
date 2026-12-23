import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Layout, LayoutContent, LayoutFooter, LayoutHeader, HStack, VStack, StackItem } from "@astryxdesign/core/Layout";
import { Stepper, Step } from "@astryxdesign/core/Stepper";
import { Heading, Text } from "@astryxdesign/core/Text";
import { Banner } from "@astryxdesign/core/Banner";
import { Button } from "@astryxdesign/core/Button";
import { CheckboxInput } from "@astryxdesign/core/CheckboxInput";
import { TextInput } from "@astryxdesign/core/TextInput";
import { Switch } from "@astryxdesign/core/Switch";
import { List, ListItem } from "@astryxdesign/core/List";
import { useToast } from "@astryxdesign/core/Toast";

import { api, DEMO, type Agent, type Project } from "../api";
import { subscribe } from "../events";
import { useApp } from "../App";
import { QrPanel } from "../components/common";
import { AgentToken } from "../components/AgentToken";
import { ConnectAgent } from "../components/ConnectAgent";
import { ConnectRequestCards } from "../components/ConnectRequests";
import { useConnectRequests } from "../connect";
import { Collapsible } from "@astryxdesign/core/Collapsible";
import { errorText } from "../util";

const DONE_KEY = "pigeonhole.onboarding";

export function onboardingDone(): boolean {
  try {
    return localStorage.getItem(DONE_KEY) === "done";
  } catch {
    return false;
  }
}

function markDone() {
  try {
    localStorage.setItem(DONE_KEY, "done");
  } catch {
    // ignore
  }
}

export default function Onboarding({ onDone }: { onDone: () => void }) {
  const { t } = useTranslation();
  const toast = useToast();
  const { status, refreshStatus } = useApp();
  const [step, setStep] = useState(status.risk_ack ? 1 : 0);
  const [understood, setUnderstood] = useState(false);
  const [project, setProject] = useState<Project | null>(null);
  const [projectName, setProjectName] = useState("");
  const [agentName, setAgentName] = useState("claude-code");
  const [canWrite, setCanWrite] = useState(false);
  const [token, setToken] = useState<string | null>(null);
  const requests = useConnectRequests();
  // Agents connected so far (by approval or token): step 3 says so instead of skipping silently.
  const [connected, setConnected] = useState<Agent[]>([]);
  const loadAgents = useCallback(async () => {
    try {
      setConnected((await api.agents()).filter((a) => !a.revoked_at));
    } catch {
      // keep the last list
    }
  }, []);
  useEffect(() => {
    void loadAgents();
    return subscribe((ev) => {
      if (ev.event === "open" || ev.event === "connect_requests") void loadAgents();
    });
  }, [loadAgents]);

  useEffect(() => {
    // Returning users already have projects: reuse the first active one.
    void api
      .projects()
      .then((ps) => setProject((p) => p ?? ps.find((x) => !x.archived) ?? null))
      .catch(() => {});
  }, []);

  const finish = () => {
    markDone();
    onDone();
  };
  const fail = (e: unknown) => toast({ body: errorText(e, t), type: "error" });
  const onConnected = useCallback(() => void refreshStatus(), [refreshStatus]);

  useEffect(() => {
    if (DEMO) return; // screenshot builds never contact WhatsApp
    if (step === 1 && (status.state === "disconnected" || status.state === "logged_out")) {
      void api.connect().catch(() => {});
    }
  }, [step, status.state]);

  const steps = [t("onboarding.steps.risk"), t("onboarding.steps.link"), t("onboarding.steps.project"), t("onboarding.steps.agent")];

  return (
    <Layout
      height="fill"
      contentWidth={880}
      header={
        <LayoutHeader padding={4}>
          <VStack gap={4}>
            <div className="ph-hero">
              <HStack gap={4} vAlign="center">
                <img className="ph-hero-logo" src="/logo.png" width={64} height={64} alt="" />
                <StackItem size="fill">
                  <VStack gap={1}>
                    <Heading level={1}>{t("onboarding.title")}</Heading>
                    <Text color="secondary">{t("onboarding.tagline")}</Text>
                  </VStack>
                </StackItem>
                {status.risk_ack && (
                  <span className="ph-nowrap">
                    <Button variant="ghost" label={t("onboarding.skip")} onClick={finish} />
                  </span>
                )}
              </HStack>
            </div>
            <Stepper activeStep={step} label={t("onboarding.progress")}>
              {steps.map((s, i) => (
                <Step key={s} step={i} label={s} />
              ))}
            </Stepper>
          </VStack>
        </LayoutHeader>
      }
      content={
        <LayoutContent padding={4} role="main">
          {step === 0 && (
            <VStack gap={4}>
              <Banner status="warning" title={t("onboarding.risk.title")} description={t("onboarding.risk.lead")} collapsible={false} />
              <List listStyle="disc" density="compact">
                <ListItem label={<Text>{t("onboarding.risk.p1")}</Text>} />
                <ListItem label={<Text>{t("onboarding.risk.p2")}</Text>} />
                <ListItem label={<Text>{t("onboarding.risk.p3")}</Text>} />
                <ListItem label={<Text>{t("onboarding.risk.p4")}</Text>} />
              </List>
              <CheckboxInput label={t("onboarding.risk.accept")} value={understood} onChange={setUnderstood} />
            </VStack>
          )}
          {step === 1 &&
            (status.state === "connected" && !DEMO ? (
              <Banner status="success" title={t("onboarding.link.done", { phone: status.phone })} collapsible={false} />
            ) : (
              <QrPanel onConnected={onConnected} />
            ))}
          {step === 2 && (
            <VStack gap={4} maxWidth={520}>
              <Text as="p" display="block">
                {t("onboarding.project.lead")}
              </Text>
              {project ? (
                <Banner status="success" title={t("onboarding.project.ready", { name: project.name })} description={t("onboarding.project.membersLater")} collapsible={false} />
              ) : (
                <TextInput
                  label={t("projects.name")}
                  placeholder={t("projects.namePlaceholder")}
                  value={projectName}
                  onChange={setProjectName}
                  hasAutoFocus
                />
              )}
            </VStack>
          )}
          {step === 3 && (
            <VStack gap={4} maxWidth={720}>
              {token ? (
                <AgentToken token={token} />
              ) : (
                <>
                  <Text as="p" display="block">
                    {t("onboarding.agent.lead", { project: project?.name ?? "" })}
                  </Text>
                  {connected.length > 0 && (
                    <Banner
                      status="success"
                      title={t("onboarding.agent.connected", { names: connected.map((a) => a.name).join(", ") })}
                      collapsible={false}
                    />
                  )}
                  <ConnectRequestCards requests={requests} />
                  <ConnectAgent />
                  <Collapsible defaultIsOpen={false} trigger={<Text weight="medium">{t("connect.advanced")}</Text>}>
                    <VStack gap={3} paddingBlockStart={2}>
                      <Text type="supporting" color="secondary">
                        {t("connect.advancedHint")}
                      </Text>
                      <TextInput label={t("agents.name")} description={t("agents.nameHint")} value={agentName} onChange={setAgentName} />
                      <Switch label={t("agents.canWrite")} description={t("agents.canWriteHint")} value={canWrite} onChange={setCanWrite} />
                      <HStack>
                        <Button
                          variant="secondary"
                          label={t("agents.create")}
                          isDisabled={!agentName.trim() || !project}
                          clickAction={async () => {
                            try {
                              const r = await api.createAgent(agentName.trim(), [project!.id], canWrite);
                              setToken(r.token);
                            } catch (e) {
                              fail(e);
                            }
                          }}
                        />
                      </HStack>
                    </VStack>
                  </Collapsible>
                </>
              )}
            </VStack>
          )}
        </LayoutContent>
      }
      footer={
        <LayoutFooter hasDivider padding={3}>
          <HStack gap={2} hAlign="end">
            {step > 1 && !token && <Button variant="ghost" label={t("common.back")} onClick={() => setStep(step - 1)} />}
            {step === 0 && (
              <Button
                variant="primary"
                label={t("common.continue")}
                isDisabled={!understood}
                clickAction={async () => {
                  try {
                    await api.riskAck();
                    await refreshStatus();
                    setStep(1);
                  } catch (e) {
                    fail(e);
                  }
                }}
              />
            )}
            {step === 1 && (
              <Button
                variant={status.state === "connected" ? "primary" : "secondary"}
                label={status.state === "connected" ? t("common.continue") : t("onboarding.link.later")}
                onClick={() => setStep(2)}
              />
            )}
            {step === 2 && (
              <Button
                variant="primary"
                label={t("common.continue")}
                isDisabled={!project && !projectName.trim()}
                clickAction={async () => {
                  try {
                    if (!project) setProject(await api.createProject(projectName.trim()));
                    setStep(3);
                  } catch (e) {
                    fail(e);
                  }
                }}
              />
            )}
            {step === 3 &&
              (token || connected.length > 0 ? (
                <Button variant="primary" label={t("onboarding.finish")} onClick={finish} />
              ) : (
                // Nothing connected yet: say that finishing leaves it for later.
                <Button variant="secondary" label={t("onboarding.agent.later")} onClick={finish} />
              ))}
          </HStack>
        </LayoutFooter>
      }
    />
  );
}
