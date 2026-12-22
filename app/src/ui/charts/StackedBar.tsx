import { Text } from "@astryxdesign/core/Text";

import type { Series } from "./common";
import { shares } from "./scale";

export type Segment = { key: string; label: string; value: number; series: Series };

/**
 * One horizontal bar split into parts, with a legend that carries the numbers (so the chart
 * never depends on color alone).
 */
export function StackedBar({ segments, label, format = String }: { segments: Segment[]; label: string; format?: (n: number) => string }) {
  const parts = shares(segments.map((s) => s.value));
  const summary = segments.map((s) => `${s.label} ${format(s.value)}`).join(", ");
  return (
    <div className="ph-stack">
      <div className="ph-stack-bar" role="img" aria-label={`${label}: ${summary}`}>
        {segments.map((s, i) =>
          parts[i] > 0 ? (
            <div key={s.key} className="ph-stack-seg" data-series={s.series} style={{ flexGrow: parts[i] }} title={`${s.label}: ${format(s.value)}`} />
          ) : null,
        )}
      </div>
      <ul className="ph-legend" aria-hidden>
        {segments.map((s) => (
          <li key={s.key}>
            <span className="ph-legend-swatch" data-series={s.series} />
            <Text type="supporting" color="secondary">
              {s.label}
            </Text>
            <Text type="supporting" weight="semibold" hasTabularNumbers>
              {format(s.value)}
            </Text>
          </li>
        ))}
      </ul>
    </div>
  );
}
