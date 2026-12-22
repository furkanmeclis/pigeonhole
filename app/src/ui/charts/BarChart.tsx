import { useEffect, useId, useRef, useState } from "react";

import { niceMax } from "../pages/report/logic";

export type Bar = { label: string; value: number; title: string };

/**
 * A plain SVG bar chart: no dependency, styled with CSS classes (`ph-chart*`) and theme
 * variables so a later design pass can restyle it. Bars are buttons when onSelect is given.
 */
export function BarChart({
  bars,
  label,
  height = 180,
  metric,
  onSelect,
}: {
  bars: Bar[];
  label: string;
  height?: number;
  /** Set as data-metric, for the bar color. */
  metric?: string;
  onSelect?: (i: number) => void;
}) {
  const id = useId();
  const box = useRef<HTMLDivElement>(null);
  const [W, setW] = useState(600);
  // Drawn at the container's real width, so text and bars are never stretched.
  useEffect(() => {
    const el = box.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(([e]) =>
      setW(Math.max(200, Math.round(e.contentRect.width))),
    );
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  const max = niceMax(Math.max(0, ...bars.map((b) => b.value)));
  const top = 12;
  const bottom = 26;
  const left = 40;
  const plotH = height - top - bottom;
  const slot = (W - left) / Math.max(1, bars.length);
  const barW = Math.max(2, Math.min(48, slot * 0.7));
  // Show every label when they fit, else every 2nd, 3rd …
  const every = Math.max(1, Math.ceil((bars.length * 44) / (W - left)));
  const ticks = [0, max / 2, max];
  return (
    <div ref={box}>
      <svg
        className="ph-chart"
        data-metric={metric}
        viewBox={`0 0 ${W} ${height}`}
        width={W}
        height={height}
        role="img"
        aria-labelledby={`${id}-t`}
      >
        <title id={`${id}-t`}>{label}</title>
        {ticks.map((v) => {
          const y = top + plotH - (v / max) * plotH;
          return (
            <g key={v}>
              <line className="ph-chart-grid" x1={left} x2={W} y1={y} y2={y} />
              <text
                className="ph-chart-axis"
                x={left - 8}
                y={y + 4}
                textAnchor="end"
              >
                {Number.isInteger(v) ? v : ""}
              </text>
            </g>
          );
        })}
        {bars.map((b, i) => {
          const h = (b.value / max) * plotH;
          const x = left + i * slot + (slot - barW) / 2;
          return (
            <g
              key={i}
              className={
                onSelect ? "ph-chart-bar is-clickable" : "ph-chart-bar"
              }
              onClick={onSelect ? () => onSelect(i) : undefined}
            >
              <title>{b.title}</title>
              {/* A full-height hit area so thin bars are easy to hover and click. */}
              <rect
                className="ph-chart-hit"
                x={left + i * slot}
                y={top}
                width={slot}
                height={plotH}
              />
              <rect
                className="ph-chart-fill"
                x={x}
                y={top + plotH - h}
                width={barW}
                height={Math.max(h, b.value > 0 ? 1.5 : 0)}
                rx={Math.min(4, barW / 4)}
              />
              {i % every === 0 && (
                <text
                  className="ph-chart-axis"
                  x={x + barW / 2}
                  y={height - 8}
                  textAnchor="middle"
                >
                  {b.label}
                </text>
              )}
            </g>
          );
        })}
      </svg>
    </div>
  );
}
