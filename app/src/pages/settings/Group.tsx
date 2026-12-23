import type { ReactNode } from "react";
import { Section } from "../../ui/Section";

/** A settings section: title and hint on the left, controls on the right. */
export function Group({ title, hint, children }: { title: string; hint: string; children: ReactNode }) {
  return (
    <Section title={title} hint={hint}>
      {children}
    </Section>
  );
}
