import { useTranslation } from "react-i18next";
import { MultiSelector } from "@astryxdesign/core/MultiSelector";
import type { Project } from "../api";

/** Which projects an agent may use: the same picker when approving, creating and editing. */
export function ProjectPicker({ projects, value, onChange }: { projects: Project[]; value: string[]; onChange: (ids: string[]) => void }) {
  const { t } = useTranslation();
  return (
    <MultiSelector
      label={t("agents.projects")}
      description={t("agents.projectsHint")}
      options={projects.map((p) => ({ value: p.id, label: p.name }))}
      value={value}
      onChange={onChange}
      triggerDisplay="badges"
      hasSearch
      placeholder={t("agents.pickProjects")}
      emptyText={t("agents.noProjects")}
    />
  );
}
