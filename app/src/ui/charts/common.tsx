import { useEffect, useRef, useState, type ReactNode, type RefObject } from "react";

/** Chart colors: the theme's categorical data tokens (sky, mint, amber, coral, …). */
export type Series = "blue" | "teal" | "purple" | "orange" | "red" | "neutral";

/** Draws at the container's real width, so text and bars are never stretched. */
export function useWidth(initial: number): [RefObject<HTMLDivElement | null>, number] {
  const box = useRef<HTMLDivElement>(null);
  const [w, setW] = useState(initial);
  useEffect(() => {
    const el = box.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(([e]) => setW(Math.max(40, Math.round(e.contentRect.width))));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  return [box, w];
}

/** A small value label above a point of the chart (hover and keyboard focus). */
export function ChartTip({ x, y, width, children }: { x: number; y: number; width: number; children: ReactNode }) {
  // Keep the label inside the chart: anchor it left or right near the edges.
  const side = x < 90 ? "start" : x > width - 90 ? "end" : "center";
  return (
    <div className="ph-chart-tip" data-side={side} style={{ left: x, top: y }} aria-hidden>
      {children}
    </div>
  );
}
