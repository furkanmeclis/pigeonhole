import { Icon } from "@astryxdesign/core/Icon";

import type { IconComponent, Tone } from "./icons";

const ICON_COLOR = { accent: "accent", success: "success", warning: "warning", error: "error", secondary: "secondary" } as const;

/**
 * An icon on a soft tint of its tone (sky, mint, amber, coral or gray): page headers, summary
 * cards, activity rows and empty states.
 */
export function ToneIcon({ icon, tone = "accent", size = "sm", label }: { icon: IconComponent; tone?: Tone; size?: "sm" | "md" | "lg"; label?: string }) {
  return (
    <span className="ph-tone" data-tone={tone} data-size={size}>
      <Icon icon={icon} size={size} color={ICON_COLOR[tone]} label={label} />
    </span>
  );
}
