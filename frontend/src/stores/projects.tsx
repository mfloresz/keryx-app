import * as React from "react";

import { translateCurrent } from "#/i18n";
import { apiFetch, readError } from "#/services/http";

export interface ProjectSummary {
  id: string;
  name: string;
  description?: string;
  ownerId?: string;
  createdAt?: string;
  updatedAt?: string;
  fileCount: number;
  totalSize: number;
}

export interface ProjectFile {
  path: string;
  size: number;
  updatedAt: string;
}



interface ProjectsContextValue {
  projects: ProjectSummary[];
  isLoading: boolean;
  error: string | null;
  fetchProjects: () => Promise<void>;
  createProject: (payload: {
    name: string;
    description?: string;
  }) => Promise<ProjectSummary>;
  updateProject: (
    id: string,
    payload: { name: string; description?: string },
  ) => Promise<ProjectSummary>;
  deleteProject: (id: string) => Promise<void>;
  listFiles: (projectId: string) => Promise<ProjectFile[]>;
  getFile: (projectId: string, path: string) => Promise<string>;
  putFile: (
    projectId: string,
    path: string,
    content: string,
  ) => Promise<void>;
  deleteFile: (projectId: string, path: string) => Promise<void>;
}

const ProjectsContext = React.createContext<ProjectsContextValue | null>(null);

export function ProjectsProvider({
  children,
}: {
  children: React.ReactNode;
}) {
  const [projects, setProjects] = React.useState<ProjectSummary[]>([]);
  const [isLoading, setIsLoading] = React.useState(false);
  const [error, setError] = React.useState<string | null>(null);

  const fetchProjects = React.useCallback(async () => {
    setIsLoading(true);
    setError(null);
    try {
      const res = await apiFetch("/api/projects");
      if (!res.ok)
        throw await readError(res, translateCurrent("projects.loadFailed"));
      setProjects((await res.json()) as ProjectSummary[]);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
      if (import.meta.env.DEV) console.error("[projects] fetch failed", err);
    } finally {
      setIsLoading(false);
    }
  }, []);

  const createProject = React.useCallback(
    async (payload: { name: string; description?: string }) => {
      const res = await apiFetch("/api/projects", {
        method: "POST",
        body: JSON.stringify(payload),
      });
      if (!res.ok)
        throw await readError(
          res,
          translateCurrent("projects.createFailed"),
        );
      const created = (await res.json()) as ProjectSummary;
      created.fileCount = 0;
      created.totalSize = 0;
      setProjects((current) => [created, ...current]);
      return created;
    },
    [],
  );

  const updateProject = React.useCallback(
    async (id: string, payload: { name: string; description?: string }) => {
      const res = await apiFetch(`/api/projects/${encodeURIComponent(id)}`, {
        method: "PATCH",
        body: JSON.stringify(payload),
      });
      if (!res.ok)
        throw await readError(
          res,
          translateCurrent("projects.updateFailed"),
        );
      const updated = (await res.json()) as ProjectSummary;
      setProjects((current) =>
        current.map((p) => (p.id === id ? { ...p, ...updated } : p)),
      );
      return updated;
    },
    [],
  );

  const deleteProject = React.useCallback(async (id: string) => {
    const res = await apiFetch(`/api/projects/${encodeURIComponent(id)}`, {
      method: "DELETE",
    });
    if (!res.ok)
      throw await readError(res, translateCurrent("projects.deleteFailed"));
    setProjects((current) => current.filter((p) => p.id !== id));
  }, []);

  const listFiles = React.useCallback(async (projectId: string) => {
    const res = await apiFetch(
      `/api/projects/${encodeURIComponent(projectId)}/files`,
    );
    if (!res.ok)
      throw await readError(
        res,
        translateCurrent("projects.listFilesFailed"),
      );
    return (await res.json()) as ProjectFile[];
  }, []);

  const getFile = React.useCallback(
    async (projectId: string, path: string) => {
      const res = await apiFetch(
        `/api/projects/${encodeURIComponent(projectId)}/file?path=${encodeURIComponent(path)}`,
      );
      if (!res.ok)
        throw await readError(
          res,
          translateCurrent("projects.readFileFailed"),
        );
      const data = (await res.json()) as { content?: string };
      return data.content ?? "";
    },
    [],
  );

  const putFile = React.useCallback(
    async (projectId: string, path: string, content: string) => {
      const res = await apiFetch(
        `/api/projects/${encodeURIComponent(projectId)}/file`,
        { method: "PUT", body: JSON.stringify({ path, content }) },
      );
      if (!res.ok)
        throw await readError(
          res,
          translateCurrent("projects.writeFileFailed"),
        );
    },
    [],
  );

  const deleteFile = React.useCallback(
    async (projectId: string, path: string) => {
      const res = await apiFetch(
        `/api/projects/${encodeURIComponent(projectId)}/file?path=${encodeURIComponent(path)}`,
        { method: "DELETE" },
      );
      if (!res.ok)
        throw await readError(
          res,
          translateCurrent("projects.deleteFileFailed"),
        );
    },
    [],
  );

  const value = React.useMemo<ProjectsContextValue>(
    () => ({
      projects,
      isLoading,
      error,
      fetchProjects,
      createProject,
      updateProject,
      deleteProject,
      listFiles,
      getFile,
      putFile,
      deleteFile,
    }),
    [
      projects,
      isLoading,
      error,
      fetchProjects,
      createProject,
      updateProject,
      deleteProject,
      listFiles,
      getFile,
      putFile,
      deleteFile,
    ],
  );

  return (
    <ProjectsContext.Provider value={value}>
      {children}
    </ProjectsContext.Provider>
  );
}

export function useProjectsStore(): ProjectsContextValue {
  const context = React.useContext(ProjectsContext);
  if (!context) {
    throw new Error("useProjectsStore must be used inside a ProjectsProvider");
  }
  return context;
}
