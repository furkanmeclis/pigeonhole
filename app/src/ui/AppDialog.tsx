import type { ReactNode } from "react";
import { Dialog, DialogHeader } from "@astryxdesign/core/Dialog";
import { HStack, Layout, LayoutContent, LayoutFooter, VStack } from "@astryxdesign/core/Layout";

/**
 * Tallest a dialog may be: the window less a gutter above and below. Dialogs grow with their
 * content up to this and then their body scrolls.
 */
export const DIALOG_MAX_HEIGHT = "calc(100dvh - 32px)";

/**
 * Every modal in the app. Astryx's Dialog is a flex column with a fixed maximum height; a
 * Layout inside it gives the header (DialogHeader, a LayoutHeader) and the footer their natural
 * height and makes LayoutContent the one region that scrolls. So the title and the actions stay
 * in view in a short window and only the body moves.
 */
export function AppDialog({
  isOpen,
  onOpenChange,
  title,
  subtitle,
  purpose = "form",
  width = 480,
  hasClose = true,
  footer,
  bodyLabel,
  gap = 4,
  children,
}: {
  isOpen: boolean;
  onOpenChange: (open: boolean) => void;
  title: ReactNode;
  subtitle?: ReactNode;
  /** Astryx dismissal rules: form keeps Escape and ignores backdrop clicks, required allows neither. */
  purpose?: "form" | "required" | "info";
  width?: number | string;
  /** Show the header's close button (off for dialogs that must be answered). */
  hasClose?: boolean;
  /** Actions, aligned to the end. They wrap onto a second line in a narrow window. */
  footer?: ReactNode;
  /** Names the scrolling body for assistive technology. */
  bodyLabel?: string;
  gap?: 2 | 3 | 4;
  children: ReactNode;
}) {
  return (
    <Dialog isOpen={isOpen} onOpenChange={onOpenChange} purpose={purpose} width={width} maxHeight={DIALOG_MAX_HEIGHT} className="ph-dialog">
      <Layout
        header={<DialogHeader title={title} subtitle={subtitle} onOpenChange={hasClose ? onOpenChange : undefined} />}
        content={
          <LayoutContent label={bodyLabel} className="ph-dialog-body">
            <VStack gap={gap}>{children}</VStack>
          </LayoutContent>
        }
        footer={
          footer ? (
            <LayoutFooter>
              <HStack gap={2} hAlign="end" vAlign="center" wrap="wrap">
                {footer}
              </HStack>
            </LayoutFooter>
          ) : undefined
        }
      />
    </Dialog>
  );
}
