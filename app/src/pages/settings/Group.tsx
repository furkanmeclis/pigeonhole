import type { ReactNode } from "react";
import { VStack } from "@astryxdesign/core/Layout";
import { Grid } from "@astryxdesign/core/Grid";
import { Heading, Text } from "@astryxdesign/core/Text";

/** A settings section: title and hint on the left, controls on the right. */
export function Group({ title, hint, children }: { title: string; hint: string; children: ReactNode }) {
  return (
    <Grid columns={{ minWidth: 300, max: 2 }} gap={8}>
      <VStack gap={1}>
        <Heading level={3} accessibilityLevel={2}>
          {title}
        </Heading>
        <Text type="supporting" color="secondary">
          {hint}
        </Text>
      </VStack>
      <VStack gap={4}>{children}</VStack>
    </Grid>
  );
}
