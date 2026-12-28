import { req } from "./api";
import type { Tree } from "./types";

/** Élément de la corbeille (un dossier compte pour un, avec tout son contenu). */
export interface TrashItem {
  id: string;
  kind: "entry" | "folder" | "credential";
  itemId: string;
  name: string;
  detail: string;
  /** Type de l'entrée (ssh, rdp…), vide pour un dossier ou un identifiant. */
  protocol: string;
  origin: string;
  originExists: boolean;
  deletedAt: string;
  deletedBy: string;
  expiresAt: string | null;
  bySync: boolean;
  entries: number;
  folders: number;
  attachments: number;
}

export interface Trash {
  retentionDays: number;
  items: TrashItem[];
}

export interface TrashRestored {
  kind: TrashItem["kind"];
  itemId: string;
  name: string;
  atRoot: boolean;
  detached: number;
}

export const trashApi = {
  list: () => req<Trash>("GET", "/api/trash"),
  restore: (id: string) => req<TrashRestored>("POST", `/api/trash/${encodeURIComponent(id)}/restore`),
  remove: (id: string) => req<void>("DELETE", `/api/trash/${encodeURIComponent(id)}`),
  empty: () => req<{ deleted: number }>("DELETE", "/api/trash"),
  setRetention: (retentionDays: number) => req<Trash>("PUT", "/api/trash/settings", { retentionDays }),
};

/** Version antérieure, comparée champ par champ à la version actuelle. */
export interface Version {
  id: number;
  at: string;
  user: string;
  bySync: boolean;
  changed: string[];
  fields: { label: string; old: string; current: string; changed: boolean }[];
}

export type VersionedType = "entry" | "folder";

const versionsPath = (type: VersionedType, id: string) => `/api/${type === "entry" ? "entries" : "folders"}/${encodeURIComponent(id)}/history`;

export const historyApi = {
  list: (type: VersionedType, id: string) => req<Version[]>("GET", versionsPath(type, id)),
  restore: (type: VersionedType, id: string, version: number) => req<{ name: string }>("POST", `${versionsPath(type, id)}/${version}/restore`),
};

/** Contenu d'un dossier, sous-dossiers compris (affiché avant sa suppression). */
export function folderContent(tree: Tree, id: string): { folders: number; entries: number } {
  const under = new Set([id]);
  for (let grew = true; grew; ) {
    grew = false;
    for (const f of tree.folders) {
      if (f.parentId && under.has(f.parentId) && !under.has(f.id)) {
        under.add(f.id);
        grew = true;
      }
    }
  }
  return { folders: under.size - 1, entries: tree.entries.filter((e) => e.folderId && under.has(e.folderId)).length };
}
