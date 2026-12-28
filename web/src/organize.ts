// Organisation des entrées (étiquettes, champs personnalisés, recherche,
// récents, identifiants saisis à l'ouverture). Même logique que Relay Desktop
// (core/src/organize.rs) : garder les deux en phase.
import { effectiveCredential } from "./credentials";
import type { Credential, Entry, Kind, PromptedCredentials, Tree } from "./types";

export interface CustomField {
  name: string;
  value: string;
  hidden: boolean;
}

export function tagsOf(e: { settings?: Record<string, unknown> }): string[] {
  const t = e.settings?.tags;
  return Array.isArray(t) ? t.filter((x): x is string => typeof x === "string") : [];
}

export function fieldsOf(e: { settings?: Record<string, unknown> }): CustomField[] {
  const f = e.settings?.customFields;
  if (!Array.isArray(f)) return [];
  return f
    .filter((x) => x && typeof x === "object")
    .map((x) => ({ name: String(x.name ?? ""), value: String(x.value ?? ""), hidden: x.hidden === true }));
}

/** Espaces normalisés, vides et doublons (casse ignorée) retirés. */
export function normalizeTags(list: string[]): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const raw of list) {
    const t = raw.split(/\s+/).filter(Boolean).join(" ");
    if (!t || seen.has(t.toLowerCase())) continue;
    seen.add(t.toLowerCase());
    out.push(t);
  }
  return out;
}

export function allTags(entries: Entry[]): string[] {
  return normalizeTags(entries.flatMap(tagsOf)).sort((a, b) => a.localeCompare(b, "fr", { sensitivity: "base" }));
}

export interface SearchFilters {
  tag: string;
  kind: Kind | "";
}

/** Texte recherchable : nom, hôte, URL, utilisateur, notes, étiquettes, champs non masqués. */
export function searchText(e: Entry): string[] {
  return [e.name, e.host, e.url, e.username, e.notes, ...tagsOf(e), ...fieldsOf(e).filter((f) => !f.hidden).map((f) => f.value)];
}

/** Chaque mot de la requête doit apparaître dans au moins un champ (sans casse). */
export function matchEntry(e: Entry, query: string, f: SearchFilters): boolean {
  if (f.kind && e.kind !== f.kind) return false;
  if (f.tag && !tagsOf(e).some((t) => t.toLowerCase() === f.tag.toLowerCase())) return false;
  const terms = query.toLowerCase().split(/\s+/).filter(Boolean);
  if (!terms.length) return true;
  const hay = searchText(e).map((v) => (v ?? "").toLowerCase());
  return terms.every((t) => hay.some((v) => v.includes(t)));
}

// ---------- Récents (par utilisateur, localStorage) ----------

export const RECENT_MAX = 15;
const recentKey = (user: string) => `relay.recent:${user}`;

export function loadRecent(user: string): string[] {
  try {
    const raw = localStorage.getItem(recentKey(user)) ?? localStorage.getItem("relay.recent") ?? "[]";
    const v = JSON.parse(raw);
    return Array.isArray(v) ? v.filter((x) => typeof x === "string").slice(0, RECENT_MAX) : [];
  } catch {
    return [];
  }
}

export function saveRecent(user: string, ids: string[]) {
  localStorage.setItem(recentKey(user), JSON.stringify(ids.slice(0, RECENT_MAX)));
}

export const pushRecent = (ids: string[], id: string) => [id, ...ids.filter((x) => x !== id)].slice(0, RECENT_MAX);

// ---------- Identifiants saisis à l'ouverture ----------

// Mémoire de l'onglet uniquement : jamais localStorage/sessionStorage.
const remembered = new Map<string, PromptedCredentials>();
export const recallCredentials = (entryId: string) => remembered.get(entryId);
export const rememberCredentials = (entryId: string, c: PromptedCredentials) => remembered.set(entryId, c);
export const forgetCredentials = (entryId: string) => remembered.delete(entryId);

/** Demande explicite, ou RDP/SSH sans aucun identifiant (ni hérité). */
export function needsPrompt(tree: Tree, e: Entry): boolean {
  if (e.kind === "web" || e.kind === "pve") return false;
  if (e.settings?.promptCredentials === true) return true;
  return (e.kind === "rdp" || e.kind === "ssh") && !e.username && !effectiveCredential(tree, e).id;
}

/** Pré-remplissage : utilisateur de l'entrée, sinon de l'identifiant (hérité). */
export function promptDefaults(tree: Tree, credentials: Credential[], e: Entry): PromptedCredentials {
  const id = effectiveCredential(tree, e).id;
  const c = credentials.find((x) => x.id === id);
  return { username: e.username || c?.username || "", password: "", domain: c?.domain ?? "" };
}
