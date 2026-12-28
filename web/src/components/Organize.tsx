import {
  Box, Building, Cloud, Copy, Cpu, Database, Eye, EyeOff, Globe, HardDrive, House, KeyRound, Laptop, Lock, Monitor,
  Network, Plus, Printer, Router, Server, Shield, Star, Terminal, Trash2, Wifi, X, Zap,
} from "lucide-react";
import { useState } from "react";
import { FOLDER_COLOR, FolderIcon, KINDS } from "../kinds";
import type { CustomField } from "../organize";
import type { Entry, Folder, Kind, PromptedCredentials } from "../types";
import { copyText } from "./Dashboard";
import { Modal } from "./Modal";

// Mêmes noms que Relay Desktop et que la liste du serveur (store.EntryIcons).
export const ICONS: Record<string, typeof Server> = {
  server: Server, monitor: Monitor, laptop: Laptop, database: Database, "hard-drive": HardDrive, cloud: Cloud,
  globe: Globe, router: Router, network: Network, shield: Shield, lock: Lock, printer: Printer, terminal: Terminal,
  box: Box, cpu: Cpu, wifi: Wifi, building: Building, house: House, star: Star, zap: Zap,
};

export const COLORS = ["#e5534b", "#f0883e", "#e3b341", "#3fb950", "#39c5cf", "#3b8eea", "#a371f7", "#db61a2", "#8b949e"];

const str = (v: unknown) => (typeof v === "string" ? v : "");

/** Icône d'une entrée : icône et couleur personnalisées, sinon celles du type. */
export function EntryGlyph({ entry, size = 16 }: { entry: Pick<Entry, "kind" | "settings">; size?: number }) {
  const s = entry.settings ?? {};
  const k = KINDS[entry.kind];
  const I = ICONS[str(s.icon)] ?? k.Icon;
  return <I size={size} color={str(s.color) || k.color} strokeWidth={2} aria-label={k.label} />;
}

export function FolderGlyph({ folder, open = false, size = 16 }: { folder: Folder; open?: boolean; size?: number }) {
  const s = folder.settings ?? {};
  const I = ICONS[str(s.icon)];
  const color = str(s.color);
  if (!I && !color) return <FolderIcon open={open} size={size} />;
  const c = color || FOLDER_COLOR;
  return I ? <I size={size} color={c} strokeWidth={2} /> : <span style={{ color: c, display: "inline-flex" }}><FolderIcon open={open} size={size} /></span>;
}

export function IconColorPicker(p: { icon: string; color: string; onChange: (icon: string, color: string) => void; fallback?: React.ReactNode }) {
  return (
    <div className="org-picker">
      <div className="org-icons" role="group" aria-label="Icône">
        <button type="button" className={`org-swatch ${!p.icon ? "on" : ""}`} title="Icône par défaut" onClick={() => p.onChange("", p.color)}>
          {p.fallback ?? "—"}
        </button>
        {Object.entries(ICONS).map(([name, I]) => (
          <button type="button" key={name} title={name} aria-label={`Icône ${name}`} className={`org-swatch ${p.icon === name ? "on" : ""}`} onClick={() => p.onChange(name, p.color)}>
            <I size={16} color={p.color || undefined} />
          </button>
        ))}
      </div>
      <div className="org-colors" role="group" aria-label="Couleur">
        <button type="button" className={`org-color none ${!p.color ? "on" : ""}`} title="Couleur par défaut" onClick={() => p.onChange(p.icon, "")}>
          <X size={12} />
        </button>
        {COLORS.map((c) => (
          <button type="button" key={c} title={c} aria-label={`Couleur ${c}`} className={`org-color ${p.color === c ? "on" : ""}`} style={{ background: c }} onClick={() => p.onChange(p.icon, c)} />
        ))}
      </div>
    </div>
  );
}

export function TagInput(p: { value: string[]; suggestions: string[]; onChange: (v: string[]) => void }) {
  const [text, setText] = useState("");
  const add = (raw: string) => {
    const t = raw.split(/\s+/).filter(Boolean).join(" ");
    if (t && !p.value.some((x) => x.toLowerCase() === t.toLowerCase())) p.onChange([...p.value, t]);
    setText("");
  };
  return (
    <div className="tag-input">
      {p.value.map((t) => (
        <span key={t} className="tag-chip">
          {t}
          <button type="button" aria-label={`Retirer ${t}`} onClick={() => p.onChange(p.value.filter((x) => x !== t))}>
            <X size={11} />
          </button>
        </span>
      ))}
      <input
        list="relay-tag-suggestions"
        aria-label="Ajouter une étiquette"
        placeholder="Ajouter une étiquette…"
        value={text}
        onChange={(e) => (e.target.value.endsWith(",") ? add(e.target.value.slice(0, -1)) : setText(e.target.value))}
        onKeyDown={(e) => {
          if (e.key === "Enter") {
            e.preventDefault();
            add(text);
          } else if (e.key === "Backspace" && !text && p.value.length) p.onChange(p.value.slice(0, -1));
        }}
        onBlur={() => text && add(text)}
      />
      <datalist id="relay-tag-suggestions">
        {p.suggestions.filter((s) => !p.value.includes(s)).map((s) => <option key={s} value={s} />)}
      </datalist>
    </div>
  );
}

export function CustomFieldsEditor(p: { value: CustomField[]; onChange: (v: CustomField[]) => void }) {
  const upd = (i: number, f: Partial<CustomField>) => p.onChange(p.value.map((x, j) => (j === i ? { ...x, ...f } : x)));
  return (
    <div className="cf-editor">
      {p.value.map((f, i) => (
        <div key={i} className="field-row">
          <input aria-label="Nom du champ" placeholder="Nom" value={f.name} onChange={(e) => upd(i, { name: e.target.value })} style={{ width: 170 }} />
          <input className="grow" aria-label="Valeur du champ" placeholder="Valeur" type={f.hidden ? "password" : "text"} autoComplete="off" value={f.value} onChange={(e) => upd(i, { value: e.target.value })} />
          <label className="check" title="Afficher en points dans la fiche">
            <input type="checkbox" checked={f.hidden} onChange={(e) => upd(i, { hidden: e.target.checked })} /> Masqué
          </label>
          <button type="button" className="icon-btn" aria-label="Supprimer le champ" onClick={() => p.onChange(p.value.filter((_, j) => j !== i))}>
            <Trash2 size={14} />
          </button>
        </div>
      ))}
      <button type="button" className="btn" onClick={() => p.onChange([...p.value, { name: "", value: "", hidden: false }])}>
        <Plus size={14} /> Ajouter un champ
      </button>
      <p className="muted small">
        Un champ « masqué » s'affiche en points dans la fiche, mais n'est pas un secret chiffré : il est stocké en clair avec
        l'entrée et exclu de la recherche. Utilisez le coffre pour les mots de passe.
      </p>
    </div>
  );
}

export function CustomFieldsView({ fields, onToast }: { fields: CustomField[]; onToast: (m: string) => void }) {
  const [shown, setShown] = useState<Set<number>>(new Set());
  return (
    <table className="props">
      <tbody>
        {fields.map((f, i) => (
          <tr key={i}>
            <th>{f.name}</th>
            <td>
              <span className="mono">{f.hidden && !shown.has(i) ? "••••••••" : f.value}</span>
              {f.hidden && (
                <button className="icon-btn" title={shown.has(i) ? "Masquer" : "Afficher"} onClick={() => setShown((s) => { const n = new Set(s); if (n.has(i)) n.delete(i); else n.add(i); return n; })}>
                  {shown.has(i) ? <EyeOff size={13} /> : <Eye size={13} />}
                </button>
              )}
              <button className="icon-btn" title="Copier" onClick={() => copyText(f.value, onToast, f.name, f.hidden)}>
                <Copy size={13} />
              </button>
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

export function FolderDialog(p: { title: string; initial?: Folder; onSubmit: (name: string, settings: Record<string, unknown>) => void; onClose: () => void }) {
  const [name, setName] = useState(p.initial?.name ?? "");
  const [icon, setIcon] = useState(str(p.initial?.settings?.icon));
  const [color, setColor] = useState(str(p.initial?.settings?.color));
  return (
    <Modal title={p.title} onClose={p.onClose} width={480}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (name.trim()) p.onSubmit(name.trim(), { ...(p.initial?.settings ?? {}), icon: icon || undefined, color: color || undefined });
        }}
      >
        <label className="field">
          <span>Nom du dossier</span>
          <input value={name} onChange={(e) => setName(e.target.value)} autoFocus required />
        </label>
        <div className="field">
          <span>Icône et couleur</span>
          <IconColorPicker icon={icon} color={color} fallback={<FolderIcon />} onChange={(i, c) => { setIcon(i); setColor(c); }} />
        </div>
        <div className="modal-footer inline">
          <button type="button" className="btn" onClick={p.onClose}>Annuler</button>
          <button type="submit" className="btn primary">OK</button>
        </div>
      </form>
    </Modal>
  );
}

/** Dialogue « Identifiants demandés à l'ouverture ». */
export function CredentialPrompt(p: {
  name: string;
  kind: Kind;
  initial: PromptedCredentials;
  onSubmit: (c: PromptedCredentials, remember: boolean) => void;
  onClose: () => void;
}) {
  const [c, setC] = useState(p.initial);
  const [remember, setRemember] = useState(false);
  return (
    <Modal title={`Connexion — ${p.name}`} icon={<KeyRound size={16} />} onClose={p.onClose} width={420}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          p.onSubmit(c, remember);
        }}
      >
        <label className="field">
          <span>Nom d'utilisateur</span>
          <input value={c.username} onChange={(e) => setC({ ...c, username: e.target.value })} autoFocus={!c.username} autoComplete="off" />
        </label>
        <label className="field">
          <span>Mot de passe</span>
          <input type="password" value={c.password} onChange={(e) => setC({ ...c, password: e.target.value })} autoFocus={!!c.username} autoComplete="off" />
        </label>
        {p.kind === "rdp" && (
          <label className="field">
            <span>Domaine</span>
            <input value={c.domain} onChange={(e) => setC({ ...c, domain: e.target.value })} placeholder="facultatif" autoComplete="off" />
          </label>
        )}
        <label className="check">
          <input type="checkbox" checked={remember} onChange={(e) => setRemember(e.target.checked)} /> Mémoriser pour cet onglet du navigateur
        </label>
        <div className="modal-footer inline">
          <button type="button" className="btn" onClick={p.onClose}>Annuler</button>
          <button type="submit" className="btn primary" disabled={!c.username && !c.password}>Se connecter</button>
        </div>
      </form>
    </Modal>
  );
}
