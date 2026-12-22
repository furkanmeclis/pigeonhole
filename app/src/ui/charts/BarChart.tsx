import { useId, useState } from "react";

import { niceMax } from "./scale";
import { ChartTip, useWidth, type Series } from "./common";

export type Bar = { label: string; value: number; title: string };

/**
 * A plain SVG bar chart: no dependency, colored by the theme's data tokens (`series`). Every bar
 * shows its value in a tooltip on hover and keyboard focus; bars are buttons when onSelect is
 * given.
 */
export function BarChart({
  bars,
  label,
  height = 180,
  series = "blue",
  onSelect,
}: {
  bars: Bar[];
  label: string;
  height?: number;
  series?: Series;
  onSelect?: (i: number) => void;
}) {
  const id = useId();
  const [box, W] = useWidth(600);
  const [tip, setTip] = useState<number | null>(null);
  const max = niceMax(Math.max(0, ...bars.map((b) => b.value)));
  const top = 12;
  const bottom = 26;
  const left = 40;
  const plotH = height - top - bottom;
  const slot = (W - left) / Math.max(1, bars.length);
  const barW = Math.max(2, Math.min(40, slot * 0.64));
  // Show every label when they fit, else every 2nd, 3rd …
  const every = Math.max(1, Math.ceil((bars.length * 44) / (W - left)));
  const ticks = [0, max / 2, max];
  const tipBar = tip === null ? null : bars[tip];
  return (
    <div ref={box} className="ph-chart-box">
      <svg
        className="ph-chart"
        data-series={series}
        viewBox={`0 0 ${W} ${height}`}
        width={W}
        height={height}
        role="group"
        aria-labelledby={`${id}-t`}
        onMouseLeave={() => setTip(null)}
      >
        <title id={`${id}-t`}>{label}</title>
        {ticks.map((v) => {
          const y = top + plotH - (v / max) * plotH;
          return (
            <g key={v} aria-hidden>
              <line className="ph-chart-grid" x1={left} x2={W} y1={y} y2={y} />
              <text className="ph-chart-axis" x={left - 8} y={y + 4} textAnchor="end">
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
              className={`ph-chart-bar${onSelect ? " is-clickable" : ""}${tip === i ? " is-active" : ""}`}
              role={onSelect ? "button" : "img"}
              tabIndex={0}
              aria-label={b.title}
              onMouseEnter={() => setTip(i)}
              onFocus={() => setTip(i)}
              onBlur={() => setTip(null)}
              onClick={onSelect ? () => onSelect(i) : undefined}
              onKeyDown={
                onSelect
                  ? (e) => {
                      if (e.key === "Enter" || e.key === " ") {
                        e.preventDefault();
                        onSelect(i);
                      }
                    }
                  : undefined
              }
            >
              {/* A full-height hit area so thin bars are easy to hover and click. */}
              <rect className="ph-chart-hit" x={left + i * slot} y={top} width={slot} height={plotH} />
              <rect
                className="ph-chart-fill"
                x={x}
                y={top + plotH - h}
                width={barW}
                height={Math.max(h, b.value > 0 ? 1.5 : 0)}
                rx={Math.min(4, barW / 4)}
              />
              {i % every === 0 && (
                <text className="ph-chart-axis" x={x + barW / 2} y={height - 8} textAnchor="middle" aria-hidden>
                  {b.label}
                </text>
              )}
            </g>
          );
        })}
      </svg>
      {tipBar && tip !== null && (
        <ChartTip x={left + tip * slot + slot / 2} y={top + plotH - (tipBar.value / max) * plotH} width={W}>
          {tipBar.title}
        </ChartTip>
      )}
    </div>
  );
}
