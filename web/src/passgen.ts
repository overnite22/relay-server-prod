// Générateur de mots de passe et de phrases de passe : tirage dans le
// navigateur (crypto.getRandomValues, sans biais de modulo), rien n'est envoyé
// au serveur. Mêmes règles que Relay Desktop (core/src/passgen.rs).
import list from "./mots-fr.txt?raw";

export const WORDS = list.split("\n").filter(Boolean);

const LOWER = "abcdefghijklmnopqrstuvwxyz";
const UPPER = "ABCDEFGHIJKLMNOPQRSTUVWXYZ";
const DIGITS = "0123456789";
/** Sans guillemets, accent grave, barre oblique inverse ni espace (échappement). */
const SYMBOLS = "!#$%&()*+,-./:;<=>?@[]^_{}~";
const AMBIGUOUS = "0Oo1lI";

export interface PasswordOptions {
  length: number;
  lower: boolean;
  upper: boolean;
  digits: boolean;
  symbols: boolean;
  /** Écarte les caractères ambigus (0 O o 1 l I). */
  readable: boolean;
}

export interface PhraseOptions {
  words: number;
  separator: string;
  capitalize: boolean;
  digit: boolean;
}

export interface Generated {
  text: string;
  bits: number;
}

export const PASSWORD: PasswordOptions = { length: 20, lower: true, upper: true, digits: true, symbols: true, readable: true };
export const PHRASE: PhraseOptions = { words: 6, separator: "-", capitalize: false, digit: false };

/** Entier uniforme dans [0, max[ : les tirages hors du dernier multiple sont rejetés. */
export function randomInt(max: number): number {
  const limit = Math.floor(0x100000000 / max) * max;
  const buf = new Uint32Array(1);
  do crypto.getRandomValues(buf);
  while (buf[0] >= limit);
  return buf[0] % max;
}

export function password(o: PasswordOptions): Generated {
  const classes = ([[o.lower, LOWER], [o.upper, UPPER], [o.digits, DIGITS], [o.symbols, SYMBOLS]] as [boolean, string][])
    .filter(([on]) => on)
    .map(([, set]) => [...set].filter((c) => !o.readable || !AMBIGUOUS.includes(c)));
  if (!classes.length) throw new Error("Cochez au moins une classe de caractères.");
  if (!Number.isInteger(o.length) || o.length < 6 || o.length > 128) throw new Error("Longueur : de 6 à 128 caractères.");
  const pool = classes.flat();
  // Uniforme parmi les mots de passe qui contiennent chaque classe cochée.
  for (;;) {
    const chars = Array.from({ length: o.length }, () => pool[randomInt(pool.length)]);
    if (classes.every((set) => chars.some((c) => set.includes(c)))) {
      return { text: chars.join(""), bits: passwordBits(classes.map((c) => c.length), o.length) };
    }
  }
}

/** log2 du nombre de mots de passe possibles (inclusion-exclusion). */
export function passwordBits(sizes: number[], length: number): number {
  const total = sizes.reduce((a, b) => a + b, 0);
  let share = 0;
  for (let mask = 0; mask < 1 << sizes.length; mask++) {
    const out = sizes.filter((_, i) => (mask >> i) & 1);
    share += (out.length % 2 ? -1 : 1) * ((total - out.reduce((a, b) => a + b, 0)) / total) ** length;
  }
  return length * Math.log2(total) + Math.log2(share);
}

export function phrase(o: PhraseOptions): Generated {
  if (!Number.isInteger(o.words) || o.words < 3 || o.words > 12) throw new Error("Nombre de mots : de 3 à 12.");
  if ([...o.separator].length > 3) throw new Error("Séparateur : 3 caractères au plus.");
  const words = Array.from({ length: o.words }, () => WORDS[randomInt(WORDS.length)]);
  const out = o.capitalize ? words.map((w) => w[0].toUpperCase() + w.slice(1)) : words;
  if (o.digit) out[randomInt(out.length)] += randomInt(10);
  return { text: out.join(o.separator), bits: o.words * Math.log2(WORDS.length) + (o.digit ? Math.log2(o.words * 10) : 0) };
}

export function strength(bits: number): { level: number; label: string } {
  if (bits < 50) return { level: 0, label: "faible" };
  if (bits < 70) return { level: 1, label: "correct" };
  if (bits < 100) return { level: 2, label: "fort" };
  return { level: 3, label: "très fort" };
}
