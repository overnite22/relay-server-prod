// Extraits de commandes : variables, touches envoyées à la session, raccourcis
// et import / export JSON. Même logique que Relay Desktop
// (core/src/snippets.rs) : garder les deux en phase.
import type { SavedCommand } from "./types";

/** Valeurs d'une session. */
export interface Vars {
  host: string;
  port: number;
  user: string;
  name: string;
}

type Piece = { t: "text" | "var" | "ask" | "secret"; v: string };

const NAMES = ["host", "port", "user", "name", "date", "time"];
const SECRETS = ["password", "pass", "pwd", "passwd", "passphrase", "secret", "mdp", "motdepasse"];

// `${user}`, `%{host}`, `#{name}` et `{{name}}` appartiennent au shell ou à un modèle.
function pieces(text: string): Piece[] {
  const out: Piece[] = [];
  let start = 0;
  for (const m of text.matchAll(/(?<![$%#{])\{([^{}\n]*)\}/g)) {
    const inner = m[1];
    let p: Piece | null = null;
    if (NAMES.includes(inner)) p = { t: "var", v: inner };
    else if (SECRETS.includes(inner.toLowerCase())) p = { t: "secret", v: m[0] };
    else if (inner.startsWith("?") && inner.slice(1).trim()) p = { t: "ask", v: inner.slice(1).trim() };
    if (!p) continue;
    if (start < m.index) out.push({ t: "text", v: text.slice(start, m.index) });
    out.push(p);
    start = m.index + m[0].length;
  }
  if (start < text.length) out.push({ t: "text", v: text.slice(start) });
  return out;
}

/** Libellés des `{?Libellé}`, dans l'ordre, sans doublon. */
export const questions = (text: string): string[] => [...new Set(pieces(text).filter((p) => p.t === "ask").map((p) => p.v))];

export const hasVariables = (text: string): boolean => pieces(text).some((p) => p.t === "var" || p.t === "ask");

/** La réponse se saisit en masqué (« Mot de passe », « Code PIN »…). */
export const masked = (label: string): boolean =>
  /mot de passe|password|passphrase|phrase secr|secret|mdp|token|jeton/i.test(label) || /(^|[^\p{L}\p{N}])(pin|otp)($|[^\p{L}\p{N}])/iu.test(label);

// Un nom d'entrée ou une réponse ne doit pas pouvoir valider une ligne.
const inline = (v: string) => v.replace(/\p{Cc}/gu, "");

/** Date et heure locales : `AAAA-MM-JJ`, `HH:MM:SS`. */
export function now(d = new Date()): { date: string; time: string } {
  const n = (v: number, w = 2) => String(v).padStart(w, "0");
  return {
    date: `${n(d.getFullYear(), 4)}-${n(d.getMonth() + 1)}-${n(d.getDate())}`,
    time: `${n(d.getHours())}:${n(d.getMinutes())}:${n(d.getSeconds())}`,
  };
}

/** Remplace les variables ; une question sans réponse donne un texte vide. */
export function expand(text: string, vars: Vars, at: { date: string; time: string }, answers: Record<string, string>): string {
  const values: Record<string, string> = { host: inline(vars.host), port: String(vars.port), user: inline(vars.user), name: inline(vars.name), ...at };
  return pieces(text)
    .map((p) => (p.t === "var" ? values[p.v] : p.t === "ask" ? inline(Object.hasOwn(answers, p.v) ? answers[p.v] : "") : p.v))
    .join("");
}

/** Touches (keysyms X11) du texte, comme une frappe ; Entrée finale seulement si `enter`. */
export function keysyms(text: string, enter: boolean): number[] {
  const out: number[] = [];
  for (const ch of text.replace(/\r\n?/g, "\n").replace(/\n+$/, "")) {
    const c = ch.codePointAt(0)!;
    if (ch === "\n") out.push(0xff0d);
    else if (ch === "\t") out.push(0xff09);
    else if (c < 0x20 || (c >= 0x7f && c < 0xa0)) continue;
    else out.push(c <= 0xff ? c : 0x01000000 | c);
  }
  if (enter) out.push(0xff0d);
  return out;
}

export const multiline = (text: string): boolean => text.replace(/[\r\n]+$/, "").includes("\n");

export interface Shortcut {
  ctrl: boolean;
  alt: boolean;
  shift: boolean;
  /** « k » ou « f5 ». */
  key: string;
}

/** Lit une saisie (« Ctrl+Maj+K ») ou la forme enregistrée (« ctrl+shift+k »). */
export function parseShortcut(s: string): Shortcut {
  const r: Shortcut = { ctrl: false, alt: false, shift: false, key: "" };
  for (const part of s.split("+").map((p) => p.trim().toLowerCase())) {
    if (part === "ctrl" || part === "control") r.ctrl = true;
    else if (part === "alt") r.alt = true;
    else if (part === "shift" || part === "maj") r.shift = true;
    else if (r.key) throw new Error("Raccourci : une seule touche, par exemple Ctrl+Maj+K.");
    else if (/^([a-z]|f([1-9]|1[0-2]))$/.test(part)) r.key = part;
    else throw new Error(`Raccourci : « ${part} » n'est ni une lettre ni F1 à F12.`);
  }
  if (r.ctrl && r.alt) throw new Error("Raccourci : Ctrl+Alt est la touche AltGr, choisissez Ctrl+Maj ou Alt+Maj.");
  if (!r.key) throw new Error("Raccourci : ajoutez une lettre ou F1 à F12.");
  if (r.key === "f11" || (r.key === "f4" && !r.shift)) throw new Error("Raccourci : F11, Ctrl+F4 et Alt+F4 sont déjà utilisés par l'application.");
  if (r.key.length > 1) {
    if (!r.ctrl && !r.alt && !r.shift) throw new Error("Raccourci : ajoutez Ctrl, Alt ou Maj (la touche seule va à la session).");
  } else if (r.ctrl && (r.key === "c" || r.key === "v")) throw new Error("Raccourci : Ctrl+Maj+C et Ctrl+Maj+V servent à copier et coller.");
  else if (!r.shift || (!r.ctrl && !r.alt)) throw new Error("Raccourci : une lettre demande Ctrl+Maj ou Alt+Maj (Ctrl+lettre va à la session).");
  return r;
}

const join = (s: Shortcut, ctrl: string, alt: string, shift: string, key: string) =>
  [s.ctrl && ctrl, s.alt && alt, s.shift && shift, key].filter(Boolean).join("+");
/** Forme enregistrée. */
export const shortcutKey = (s: Shortcut) => join(s, "ctrl", "alt", "shift", s.key);
/** Forme affichée d'un raccourci enregistré (vide s'il est illisible). */
export function shortcutLabel(stored: string): string {
  try {
    const s = parseShortcut(stored);
    return join(s, "Ctrl", "Alt", "Maj", s.key.toUpperCase());
  } catch {
    return "";
  }
}

/** Extrait associé aux touches frappées. */
export function findShortcut(list: SavedCommand[], ev: { ctrlKey: boolean; altKey: boolean; shiftKey: boolean; metaKey: boolean; key: string }): SavedCommand | undefined {
  if (ev.metaKey || (!ev.ctrlKey && !ev.altKey && !ev.shiftKey)) return undefined;
  const pressed = shortcutKey({ ctrl: ev.ctrlKey, alt: ev.altKey, shift: ev.shiftKey, key: ev.key.toLowerCase() });
  return list.find((c) => c.shortcut && c.shortcut === pressed);
}

export type SnippetInput = Omit<SavedCommand, "id">;

/** Contrôle et normalise un extrait saisi ; `others` : le reste de la bibliothèque. */
export function checked(c: SnippetInput, others: SavedCommand[]): SnippetInput {
  const r: SnippetInput = {
    name: c.name.trim(),
    category: c.category.trim(),
    description: c.description.trim(),
    command: c.command.replace(/\r\n/g, "\n"),
    enter: c.enter,
    sudo: c.sudo,
    shortcut: "",
  };
  if (!r.name || !r.command.trim()) throw new Error("Le nom et le texte sont obligatoires.");
  for (const [what, value, max] of [["nom", r.name, 200], ["catégorie", r.category, 100], ["description", r.description, 2000]] as const)
    if ([...value].length > max) throw new Error(`Trop long (${what}) : ${max} caractères au plus.`);
  if (new TextEncoder().encode(r.command).length > 64 << 10) throw new Error("Texte trop long : 64 Kio au plus.");
  const secret = pieces(r.command).find((p) => p.t === "secret");
  if (secret)
    throw new Error(`${secret.v} n'est pas une variable : Relay n'envoie jamais un mot de passe enregistré. Utilisez {?Mot de passe} pour le saisir à l'envoi.`);
  if (c.shortcut.trim()) {
    r.shortcut = shortcutKey(parseShortcut(c.shortcut));
    const other = others.find((o) => o.shortcut === r.shortcut);
    if (other) throw new Error(`Raccourci ${shortcutLabel(r.shortcut)} déjà utilisé par « ${other.name} ».`);
  }
  return r;
}

/** Extraits qui contiennent tous les mots cherchés, triés par catégorie puis par nom. */
export function search(list: SavedCommand[], query: string, category: string): SavedCommand[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  const cmp = (a: string, b: string) => a.localeCompare(b, "fr", { sensitivity: "base" });
  return list
    .filter((c) => !category || c.category === category)
    .filter((c) => {
      const hay = `${c.name}\n${c.category}\n${c.description}\n${c.command}`.toLowerCase();
      return words.every((w) => hay.includes(w));
    })
    .sort((a, b) => cmp(a.category, b.category) || cmp(a.name, b.name));
}

export const categories = (list: SavedCommand[]): string[] =>
  [...new Set(list.map((c) => c.category).filter(Boolean))].sort((a, b) => a.localeCompare(b, "fr", { sensitivity: "base" }));

const FORMAT = "relay-snippets";

export function exportSnippets(list: SavedCommand[]): string {
  const snippets = search(list, "", "").map(({ name, category, description, command, enter, shortcut, sudo }) => ({ name, category, description, command, enter, shortcut, sudo }));
  return JSON.stringify({ format: FORMAT, version: 1, snippets }, null, 2) + "\n";
}

/**
 * Extraits à créer d'après un fichier, et nombre d'extraits déjà présents.
 * Rien n'est jamais remplacé : un nom déjà pris devient « nom (2) », un
 * raccourci déjà pris est retiré.
 */
export function importSnippets(json: string, existing: SavedCommand[]): { add: SnippetInput[]; skipped: number } {
  let file: { format?: unknown; version?: unknown; snippets?: unknown };
  try {
    file = JSON.parse(json.replace(/^\uFEFF/, ""));
  } catch {
    throw new Error("Fichier d'extraits illisible.");
  }
  if (file?.format !== FORMAT || !Array.isArray(file.snippets)) throw new Error("Ce fichier n'est pas un export d'extraits Relay.");
  if (typeof file.version !== "number" || file.version > 1) throw new Error("Ce fichier vient d'une version plus récente de Relay.");
  const known: SnippetInput[] = [...existing];
  const add: SnippetInput[] = [];
  let skipped = 0;
  for (const p of file.snippets as Record<string, unknown>[]) {
    const text = (k: string) => (typeof p?.[k] === "string" ? (p[k] as string) : "");
    let c: SnippetInput;
    try {
      c = checked(
        { name: text("name"), category: text("category"), description: text("description"), command: text("command"), enter: p?.enter === true, sudo: p?.sudo === true, shortcut: "" },
        [],
      );
    } catch (e) {
      throw new Error(`Extrait « ${text("name")} » : ${(e as Error).message}`);
    }
    const taken = (n: string) => known.some((k) => k.name.toLowerCase() === n.toLowerCase());
    if (known.some((k) => k.name.toLowerCase() === c.name.toLowerCase() && k.command === c.command)) {
      skipped++;
      continue;
    }
    if (taken(c.name)) {
      let n = 2;
      while (taken(`${c.name} (${n})`)) n++;
      c.name = `${c.name} (${n})`;
    }
    try {
      const s = shortcutKey(parseShortcut(text("shortcut")));
      if (!known.some((k) => k.shortcut === s)) c.shortcut = s;
    } catch {
      // Sans raccourci, ou raccourci illisible : ignoré.
    }
    known.push(c);
    add.push(c);
  }
  return { add, skipped };
}
