import type { ReactNode } from "react";
import { VStack } from "@astryxdesign/core/Layout";
import { Heading, Text } from "@astryxdesign/core/Text";

/**
 * A page section: title and hint beside the controls when the pane is wide, stacked above them
 * when it is narrow. The breakpoint follows the pane's own width (a container query in
 * app.css), not the window's, and neither column can grow wider than the pane.
 */
export function Section({ title, hint, gap = 4, children }: { title: string; hint?: string; gap?: 3 | 4; children: ReactNode }) {
  return (
    <div className="ph-section-wrap">
      <div className="ph-section">
        <VStack gap={1}>
          <Heading level={3} accessibilityLevel={2}>
            {title}
          </Heading>
          {hint && (
            <Text type="supporting" color="secondary">
              {hint}
            </Text>
          )}
        </VStack>
        <VStack gap={gap}>{children}</VStack>
      </div>
    </div>
  );
}
