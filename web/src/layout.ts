// Disposition de la zone d'onglets : onglets, ou 2 / 4 sessions côte à côte
// (même logique que relay-desktop-core::layout).

export type LayoutMode = "tabs" | "columns" | "rows" | "grid";

export interface Tiling {
  mode: LayoutMode;
  /** Onglet affiché dans chaque panneau (null : panneau vide). */
  panes: (string | null)[];
  /** Panneau qui a le focus clavier. */
  focus: number;
}

export const TABS: Tiling = { mode: "tabs", panes: [], focus: 0 };

export function paneCount(mode: LayoutMode): number {
  return mode === "tabs" ? 1 : mode === "grid" ? 4 : 2;
}

/** Ligne / colonne CSS grid (à partir de 1) du panneau `pane`. */
export function paneCell(mode: LayoutMode, pane: number): { row: number; column: number } {
  if (mode === "columns") return { row: 1, column: pane + 1 };
  if (mode === "rows") return { row: pane + 1, column: 1 };
  return { row: Math.floor(pane / 2) + 1, column: (pane % 2) + 1 };
}

export const focused = (t: Tiling): string | null => t.panes[t.focus] ?? null;

/** Change de disposition : les sessions déjà affichées gardent leur panneau, la
 * session active reste visible, les panneaux vides prennent les autres onglets. */
export function setMode(t: Tiling, mode: LayoutMode, open: string[], active: string | null): Tiling {
  const n = paneCount(mode);
  const list = t.panes.filter((k): k is string => !!k && open.includes(k));
  for (const k of [...(active ? [active] : []), ...open]) if (!list.includes(k)) list.push(k);
  if (active) {
    const pos = list.indexOf(active);
    if (pos >= n) {
      list.splice(pos, 1);
      list.splice(Math.min(t.focus, n - 1), 0, active);
    }
  }
  const panes = Array.from({ length: n }, (_, i) => list[i] ?? null);
  const f = active ? panes.indexOf(active) : -1;
  return { mode, panes, focus: f >= 0 ? f : 0 };
}

/** Affiche `key` dans `pane` (une session déjà affichée ailleurs échange sa place). */
export function assign(t: Tiling, pane: number, key: string | null): Tiling {
  if (pane < 0 || pane >= t.panes.length) return t;
  const panes = [...t.panes];
  const other = key ? panes.indexOf(key) : -1;
  if (other >= 0) panes[other] = panes[pane];
  panes[pane] = key;
  return { ...t, panes, focus: pane };
}

/** Onglet activé : son panneau prend le focus, sinon il s'affiche dans un panneau
 * vide, à défaut dans le panneau qui a le focus. */
export function show(t: Tiling, key: string): Tiling {
  if (t.mode === "tabs" || !t.panes.length) return t;
  const p = t.panes.indexOf(key);
  if (p >= 0) return p === t.focus ? t : { ...t, focus: p };
  const empty = t.panes.indexOf(null);
  const target = empty >= 0 ? empty : Math.min(t.focus, t.panes.length - 1);
  const panes = [...t.panes];
  panes[target] = key;
  return { ...t, panes, focus: target };
}

/** Onglet fermé ou déplacé : son panneau prend le prochain onglet non affiché. */
export function remove(t: Tiling, key: string, open: string[]): Tiling {
  const p = t.panes.indexOf(key);
  if (p < 0) return t;
  const panes = [...t.panes];
  panes[p] = null;
  panes[p] = open.find((k) => k !== key && !panes.includes(k)) ?? null;
  return { ...t, panes };
}
