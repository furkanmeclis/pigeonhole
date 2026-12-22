import { useState } from "react";

import { ChartTip, type Series } from "./common";
import { linePath, sparkPoints } from "./scale";

/**
 * A small trend line (no axes) for a card or a table row. `points` carry their own tooltip text
 * ("Mon 21: 4 sent"); the whole line is labelled for screen readers by `label`.
 */
export function Sparkline({
  points,
  label,
  series = "blue",
  width = 96,
  height = 28,
}: {
  points: { value: number; title: string }[];
  label: string;
  series?: Series;
  width?: number;
  height?: number;
}) {
  const [tip, setTip] = useState<number | null>(null);
  const pts = sparkPoints(
    points.map((p) => p.value),
    width,
    height,
  );
  if (pts.length === 0) return null;
  const line = linePath(pts);
  const area = `${line} L${pts[pts.length - 1][0].toFixed(1)} ${height} L${pts[0][0].toFixed(1)} ${height} Z`;
  const slot = width / pts.length;
  return (
    <div className="ph-chart-box ph-spark" style={{ width, height }}>
      <svg
        className="ph-chart"
        data-series={series}
        width={width}
        height={height}
        viewBox={`0 0 ${width} ${height}`}
        role="img"
        aria-label={label}
        onMouseLeave={() => setTip(null)}
      >
        <path className="ph-spark-area" d={area} />
        <path className="ph-spark-line" d={line} />
        {tip !== null && <circle className="ph-spark-dot" cx={pts[tip][0]} cy={pts[tip][1]} r={2.5} />}
        {pts.map((_, i) => (
          <rect key={i} className="ph-chart-hit" x={i * slot} y={0} width={slot} height={height} onMouseEnter={() => setTip(i)}>
            <title>{points[i].title}</title>
          </rect>
        ))}
      </svg>
      {tip !== null && (
        <ChartTip x={pts[tip][0]} y={pts[tip][1]} width={width}>
          {points[tip].title}
        </ChartTip>
      )}
    </div>
  );
}
