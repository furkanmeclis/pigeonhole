import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { writeText } from "@tauri-apps/plugin-clipboard-manager";
import QRCode from "qrcode";
import { Button } from "@astryxdesign/core/Button";
import { Icon } from "@astryxdesign/core/Icon";
import { Tooltip } from "@astryxdesign/core/Tooltip";
import { Card } from "@astryxdesign/core/Card";
import { CodeBlock } from "@astryxdesign/core/CodeBlock";
import { Heading, Text } from "@astryxdesign/core/Text";
import { HStack, VStack, StackItem } from "@astryxdesign/core/Layout";
import { Spinner } from "@astryxdesign/core/Spinner";
import { StatusDot } from "@astryxdesign/core/StatusDot";
import { useToast } from "@astryxdesign/core/Toast";
import { Check, Copy } from "lucide-react";

import { DEMO, DEMO_MARKER, stream, type WaState } from "../api";
import { payload } from "../events";
import { errorText } from "../util";

/** Copies `text` with the clipboard plugin and confirms inline. Never logs the text. */
export function CopyButton({ text, label, size = "sm" }: { text: string; label: string; size?: "sm" | "md" }) {
  const { t } = useTranslation();
  const toast = useToast();
  const [done, setDone] = useState(false);
  useEffect(() => {
    if (!done) return;
    const h = setTimeout(() => setDone(false), 1500);
    return () => clearTimeout(h);
  }, [done]);
  return (
    <Button
      size={size}
      label={done ? t("common.copied") : label}
      icon={<Icon icon={done ? Check : Copy} />}
      clickAction={async () => {
        try {
          await writeText(text);
          setDone(true);
        } catch (e) {
          toast({ body: errorText(e, t), type: "error" });
        }
      }}
    />
  );
}

/** A code snippet with our own copy button (the clipboard plugin works in the bundled webview). */
export function Snippet({ code, title, copyLabel, size = "md" }: { code: string; title: string; copyLabel: string; size?: "sm" | "md" }) {
  // ph-snippet (app.css) lets long unbroken runs such as tokens wrap instead of running off
  // the right edge.
  return (
    <div className="ph-snippet">
      <CodeBlock
        code={code}
        title={title}
        hasLanguageLabel={false}
        hasCopyButton={false}
        isWrapped
        size={size}
        width="100%"
        endContent={<CopyButton text={code} label={copyLabel} />}
      />
    </div>
  );
}

export function stateVariant(s: WaState | undefined): "success" | "warning" | "error" | "accent" | "neutral" {
  switch (s) {
    case "connected":
      return "success";
    case "connecting":
      return "accent";
    case "waiting_qr":
      return "warning";
    case "logged_out":
    case "disconnected":
      return "error";
    default:
      return "neutral";
  }
}

/** `compact`: the dot alone (icon-only sidebar); the state is its accessible name and tooltip. */
export function ConnectionDot({ state, compact = false }: { state: WaState | undefined; compact?: boolean }) {
  const { t } = useTranslation();
  const label = t(`state.${state ?? "unknown"}`);
  const dot = <StatusDot variant={stateVariant(state)} label={label} isPulsing={state === "connecting"} />;
  if (compact) {
    return (
      <Tooltip content={label} placement="end">
        <span className="ph-nav-icon">{dot}</span>
      </Tooltip>
    );
  }
  return (
    <HStack gap={1.5} vAlign="center">
      {dot}
      <Text type="supporting">{label}</Text>
    </HStack>
  );
}

// Screenshot builds (VITE_DEMO=1) show a fixed placeholder code instead of contacting WhatsApp.
const DEMO_QR = DEMO ? `${DEMO_MARKER}: this is not a WhatsApp pairing code` : undefined;

/**
 * Streams pairing QR codes from /api/qr and renders the current one. Dark on light whatever
 * the theme: phone cameras read that most reliably.
 */
export function QrPanel({ onConnected }: { onConnected?: () => void }) {
  const { t } = useTranslation();
  const [code, setCode] = useState<string | null>(DEMO_QR ?? null);
  const [img, setImg] = useState<string | null>(null);
  const [state, setState] = useState<WaState | undefined>(DEMO_QR ? "waiting_qr" : undefined);

  useEffect(() => {
    if (DEMO_QR) return;
    return stream("/api/qr", {
      onEvent: (ev) => {
        if (ev.event === "qr") {
          const p = payload<{ code: string }>(ev);
          if (p?.code) setCode(p.code);
        } else if (ev.event === "state") {
          const p = payload<{ state: WaState }>(ev);
          if (!p) return;
          setState(p.state);
          if (p.state === "connected") {
            setCode(null);
            onConnected?.();
          }
        }
      },
    });
  }, [onConnected]);

  useEffect(() => {
    if (!code) {
      setImg(null);
      return;
    }
    let live = true;
    // Fixed QR colours (an image asset, not UI chrome): dark modules on a light quiet zone.
    QRCode.toDataURL(code, { errorCorrectionLevel: "L", margin: 2, width: 248, color: { dark: "#000000ff", light: "#ffffffff" } })
      .then((u) => live && setImg(u))
      .catch(() => live && setImg(null));
    return () => {
      live = false;
    };
  }, [code]);

  return (
    <HStack gap={6} vAlign="center" wrap="wrap">
      <Card padding={2} width={268} height={268}>
        <VStack hAlign="center" vAlign="center" height="100%">
          {img ? (
            <img src={img} width={248} height={248} alt={t("qr.alt")} />
          ) : state === "connected" ? (
            <Text>{t("qr.linked")}</Text>
          ) : (
            <Spinner size="lg" label={t("qr.waiting")} />
          )}
        </VStack>
      </Card>
      <StackItem size="fill">
        <VStack gap={2} maxWidth={380}>
          <Heading level={3}>{t("qr.title")}</Heading>
          <Text as="p" display="block">
            {t("qr.step1")}
          </Text>
          <Text as="p" display="block">
            {t("qr.step2")}
          </Text>
          <Text as="p" display="block">
            {t("qr.step3")}
          </Text>
          <Text type="supporting" color="secondary" display="block">
            {t("qr.refresh")}
          </Text>
        </VStack>
      </StackItem>
    </HStack>
  );
}
