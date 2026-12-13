import type { Me, Project } from '$lib/api';
import type { ProjectSectionKey } from '$lib/routing';

/** What ProjectMenuProbe mounts: a test sets it before rendering (PaneOutlet passes a layout no props). */
export const probe: { project: Project | null; me: Me | null; current: ProjectSectionKey | null } = { project: null, me: null, current: null };
