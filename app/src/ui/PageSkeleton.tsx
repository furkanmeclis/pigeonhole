import { VStack, HStack } from "@astryxdesign/core/Layout";
import { Card } from "@astryxdesign/core/Card";
import { Skeleton } from "@astryxdesign/core/Skeleton";
import { useTranslation } from "react-i18next";

/** Placeholder while a page's first data loads: a row of cards and a table-shaped block. */
export function PageSkeleton({ cards = 0, rows = 5 }: { cards?: number; rows?: number }) {
  const { t } = useTranslation();
  return (
    <VStack gap={4} aria-busy aria-label={t("common.loading")}>
      {cards > 0 && (
        <div className="ph-report-cards">
          {Array.from({ length: cards }, (_, i) => (
            <Card key={i} padding={3}>
              <VStack gap={2}>
                <HStack gap={2} vAlign="center">
                  <Skeleton width={28} height={28} radius={2} index={i} />
                  <Skeleton width="50%" height={12} index={i} />
                </HStack>
                <Skeleton width="35%" height={26} index={i} />
              </VStack>
            </Card>
          ))}
        </div>
      )}
      <Card padding={3}>
        <VStack gap={3}>
          <Skeleton width="30%" height={16} />
          {Array.from({ length: rows }, (_, i) => (
            <HStack key={i} gap={3} vAlign="center">
              <Skeleton width={28} height={28} radius={2} index={i} />
              <Skeleton width="22%" height={12} index={i} />
              <Skeleton width="38%" height={12} index={i} />
              <Skeleton width="14%" height={12} index={i} />
            </HStack>
          ))}
        </VStack>
      </Card>
    </VStack>
  );
}
