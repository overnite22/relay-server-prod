// Panneau « Extraits » : bibliothèque de commandes (celle des commandes
// enregistrées), envoyées dans une session SSH, dans toutes, ou copiées.
import { Download, FileUp, Pencil, Plus, Trash2, X } from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import { commandsApi } from "../api";
import * as sn from "../snippets";
import { sshSessions, subscribeSsh, type SshSession } from "../sshSessions";
import type { SavedCommand } from "../types";
import { copyText } from "./Dashboard";
import { Confirm, Modal } from "./Modal";

type Dest = { type: "session"; key: string } | { type: "all"; keys: string[] } | { type: "copy" };
type Dlg =
  | { type: "form"; id?: string; initial: sn.SnippetInput }
  | { type: "ask"; snippet: SavedCommand; dest: Dest; labels: string[] }
  | { type: "all"; snippet: SavedCommand; keys: string[]; answers: Record<string, string> }
  | { type: "delete"; snippet: SavedCommand };

const EMPTY: sn.SnippetInput = { name: "", command: "", description: "", category: "", enter: false, shortcut: "", sudo: false };

interface Props {
  open: boolean;
  /** Clé de l'onglet actif. */
  active: string;
  /** Valeurs des variables d'un onglet (ou de l'entrée choisie sans onglet). */
  varsOf: (key: string) => sn.Vars;
  onToast: (m: string) => void;
  onClose: () => void;
}

export function Snippets({ open, active, varsOf, onToast, onClose }: Props) {
  const [list, setList] = useState<SavedCommand[]>([]);
  const [error, setError] = useState("");
  const [query, setQuery] = useState("");
  const [category, setCategory] = useState("");
  const [selected, setSelected] = useState<string | null>(null);
  const [dlg, setDlg] = useState<Dlg | null>(null);
  const fileRef = useRef<HTMLInputElement>(null);
  const sessions = useSyncExternalStore(subscribeSsh, sshSessions);
  const target = sessions.find((s) => s.key === active);

  const reload = useCallback(
    () =>
      commandsApi.saved().then(
        (l) => {
          setList(l);
          setError("");
        },
        (e: Error) => setError(e.message),
      ),
    [],
  );
  useEffect(() => void reload(), [reload, open]);

  const cats = useMemo(() => sn.categories(list), [list]);
  const rows = useMemo(() => sn.search(list, query, cats.includes(category) ? category : ""), [list, query, category, cats]);
  const current = rows.find((c) => c.id === selected);

  const deliver = (c: SavedCommand, to: SshSession[], answers: Record<string, string>) => {
    const at = sn.now();
    for (const s of to) s.type(sn.keysyms(sn.expand(c.command, varsOf(s.key), at, answers), c.enter));
    let msg = !to.length ? "Extrait non envoyé : la session SSH est fermée." : to.length === 1 ? `Extrait « ${c.name} » envoyé à ${to[0].name}` : `Extrait « ${c.name} » envoyé à ${to.length} sessions SSH`;
    if (to.length && sn.multiline(c.command)) msg += " ; lignes exécutées au fur et à mesure";
    if (to.length && c.sudo) msg += " ; l'option sudo ne vaut que pour les commandes en masse";
    onToast(msg);
    sshSessions().find((s) => s.key === active)?.focus();
  };

  const go = (c: SavedCommand, dest: Dest, answers: Record<string, string>) => {
    if (dest.type === "copy") {
      setDlg(null);
      void copyText(sn.expand(c.command, varsOf(active), sn.now(), answers), onToast, `Extrait « ${c.name} »`);
    } else if (dest.type === "all") setDlg({ type: "all", snippet: c, keys: dest.keys, answers });
    else {
      setDlg(null);
      deliver(c, sshSessions().filter((s) => s.key === dest.key), answers);
    }
  };

  const start = (c: SavedCommand, dest: Dest) => {
    const labels = sn.questions(c.command);
    if (labels.length) setDlg({ type: "ask", snippet: c, dest, labels });
    else go(c, dest, {});
  };

  const send = (c: SavedCommand) => {
    if (target) start(c, { type: "session", key: target.key });
    else onToast("Extraits : ouvrez d'abord une session SSH connectée.");
  };
  const sendAll = (c: SavedCommand) => {
    if (sessions.length) start(c, { type: "all", keys: sessions.map((s) => s.key) });
    else onToast("Aucune session SSH connectée.");
  };

  // Raccourcis : pris avant le clavier de la session (Guacamole) active.
  const keyRef = useRef<(ev: KeyboardEvent) => void>(() => {});
  keyRef.current = (ev) => {
    if (dlg || !target || !(ev.target as HTMLElement | null)?.closest?.(".session-host")) return;
    const c = sn.findShortcut(list, ev);
    if (!c) return;
    ev.preventDefault();
    ev.stopImmediatePropagation();
    if (!ev.repeat) send(c);
  };
  useEffect(() => {
    const h = (ev: KeyboardEvent) => keyRef.current(ev);
    window.addEventListener("keydown", h, true);
    return () => window.removeEventListener("keydown", h, true);
  }, []);

  const importFile = async (f: File) => {
    try {
      const { add, skipped } = sn.importSnippets(await f.text(), list);
      for (const c of add) await commandsApi.save(c);
      onToast(`${add.length} extrait(s) importé(s)${skipped ? `, ${skipped} déjà présent(s)` : ""}`);
    } catch (e) {
      onToast(`Import des extraits : ${(e as Error).message}`);
    }
    await reload();
  };
  const exportFile = () => {
    const url = URL.createObjectURL(new Blob([sn.exportSnippets(list)], { type: "application/json" }));
    const a = document.createElement("a");
    a.href = url;
    a.download = "relay-extraits.json";
    a.click();
    window.setTimeout(() => URL.revokeObjectURL(url), 10_000);
  };

  const move = (d: number) => {
    const i = rows.findIndex((c) => c.id === selected);
    setSelected(rows[Math.min(rows.length - 1, Math.max(0, i + d))]?.id ?? null);
  };

  return (
    <>
      {open && (
        <aside className="snips" aria-label="Extraits de commandes">
          <div className="files-head">
            <span className="files-title">Extraits</span>
            <button className="icon-btn" title="Nouvel extrait" onClick={() => setDlg({ type: "form", initial: EMPTY })}><Plus size={15} /></button>
            <button className="icon-btn" title="Importer des extraits (JSON)" onClick={() => fileRef.current?.click()}><FileUp size={15} /></button>
            <button className="icon-btn" title="Exporter les extraits (JSON)" disabled={!list.length} onClick={exportFile}><Download size={15} /></button>
            <button className="icon-btn" title="Fermer le panneau" onClick={onClose}><X size={15} /></button>
            <input ref={fileRef} type="file" accept=".json,application/json" hidden aria-label="Fichier d'extraits"
              onChange={(e) => { const f = e.target.files?.[0]; e.target.value = ""; if (f) void importFile(f); }} />
          </div>
          <div className="snips-search">
            <input placeholder="Rechercher un extrait…" aria-label="Rechercher un extrait" value={query}
              onChange={(e) => setQuery(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "ArrowDown" || e.key === "ArrowUp") { e.preventDefault(); move(e.key === "ArrowDown" ? 1 : -1); }
                if (e.key === "Enter" && (current ?? rows[0])) send(current ?? rows[0]);
              }} />
            {cats.length > 0 && (
              <select aria-label="Catégorie" value={category} onChange={(e) => setCategory(e.target.value)}>
                <option value="">Toutes les catégories</option>
                {cats.map((c) => <option key={c}>{c}</option>)}
              </select>
            )}
          </div>
          <div className="snips-list">
            {error && <div className="form-error small" style={{ padding: 8 }}>{error}</div>}
            {!rows.length && !error && <div className="tree-empty">{list.length ? "Aucun résultat" : "Aucun extrait"}</div>}
            {rows.map((c) => (
              <div key={c.id} className={`snip${c.id === selected ? " selected" : ""}`} title={c.description || c.command}
                onClick={() => setSelected(c.id)} onDoubleClick={() => send(c)}>
                <div><span className="snip-name">{c.name}</span>{c.shortcut && <kbd>{sn.shortcutLabel(c.shortcut)}</kbd>}</div>
                <div className="muted small"><span className="snip-name mono">{c.command.trim().split("\n")[0]}{c.enter ? "  ⏎" : ""}</span><span>{c.category}</span></div>
              </div>
            ))}
          </div>
          {current && (
            <div className="snips-actions">
              <button className="btn primary" disabled={!target} onClick={() => send(current)}>Envoyer</button>
              <button className="btn" onClick={() => start(current, { type: "copy" })}>Copier</button>
              <span className="spacer" />
              <button className="icon-btn" title="Modifier l'extrait" onClick={() => setDlg({ type: "form", id: current.id, initial: { ...current, shortcut: sn.shortcutLabel(current.shortcut) } })}><Pencil size={14} /></button>
              <button className="icon-btn" title="Supprimer l'extrait" onClick={() => setDlg({ type: "delete", snippet: current })}><Trash2 size={14} color="var(--danger)" /></button>
              <button className="btn wide" disabled={!sessions.length} onClick={() => sendAll(current)}>Envoyer à toutes les sessions SSH ({sessions.length})…</button>
            </div>
          )}
          <div className="files-hint muted small">
            {target ? "Double-clic : envoyer à la session active." : "Ouvrez un onglet SSH pour envoyer un extrait. Ailleurs, utilisez « Copier »."}
          </div>
        </aside>
      )}

      {dlg?.type === "form" && (
        <SnippetForm initial={dlg.initial} isNew={!dlg.id} categories={cats} onClose={() => setDlg(null)}
          onSave={async (input) => {
            const saved = await commandsApi.save(sn.checked(input, list.filter((c) => c.id !== dlg.id)), dlg.id);
            await reload();
            setSelected(saved.id);
            setDlg(null);
            onToast(`Extrait « ${saved.name} » enregistré`);
          }} />
      )}
      {dlg?.type === "ask" && <AskForm title={`Extrait « ${dlg.snippet.name} »`} labels={dlg.labels} onClose={() => setDlg(null)} onSubmit={(a) => go(dlg.snippet, dlg.dest, a)} />}
      {dlg?.type === "all" && (
        <Confirm title="Envoyer à toutes les sessions" confirmLabel="Envoyer partout" onClose={() => setDlg((d) => (d === dlg ? null : d))}
          message={
            <>
              Envoyer l'extrait <b>{dlg.snippet.name}</b> à <b>{dlg.keys.length} session(s) SSH</b> :{" "}
              {sessions.filter((s) => dlg.keys.includes(s.key)).map((s) => s.name).join(", ")} ?
              <pre className="snip-preview">{dlg.snippet.command.split("\n").slice(0, 6).join("\n")}</pre>
              {dlg.snippet.enter ? "La commande sera exécutée aussitôt sur chaque serveur." : "Entrée n'est pas envoyée après le texte."}
            </>
          }
          onConfirm={() => deliver(dlg.snippet, sshSessions().filter((s) => dlg.keys.includes(s.key)), dlg.answers)} />
      )}
      {dlg?.type === "delete" && (
        <Confirm title="Supprimer l'extrait" danger confirmLabel="Supprimer" onClose={() => setDlg(null)}
          message={<>Supprimer l'extrait <b>{dlg.snippet.name}</b> ? Il disparaît aussi des commandes enregistrées, pour tous les utilisateurs.</>}
          onConfirm={() => void commandsApi.removeSaved(dlg.snippet.id).catch((e: Error) => onToast(e.message)).then(reload)} />
      )}
    </>
  );
}

function SnippetForm({ initial, isNew, categories, onSave, onClose }: { initial: sn.SnippetInput; isNew: boolean; categories: string[]; onSave: (c: sn.SnippetInput) => Promise<void>; onClose: () => void }) {
  const [c, setC] = useState(initial);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const set = (p: Partial<sn.SnippetInput>) => setC((x) => ({ ...x, ...p }));
  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await onSave(c);
    } catch (err) {
      setError((err as Error).message);
      setBusy(false);
    }
  };
  return (
    <Modal title={isNew ? "Nouvel extrait" : "Modifier l'extrait"} onClose={onClose} width={640}>
      <form onSubmit={submit}>
        <div className="field-row">
          <label className="field" style={{ flex: 2 }}><span>Nom</span><input autoFocus value={c.name} onChange={(e) => set({ name: e.target.value })} /></label>
          <label className="field"><span>Raccourci (facultatif)</span><input placeholder="Ctrl+Maj+K" value={c.shortcut} onChange={(e) => set({ shortcut: e.target.value })} /></label>
        </div>
        <div className="field-row">
          <label className="field"><span>Catégorie</span><input list="snip-cats" placeholder="Système, Web…" value={c.category} onChange={(e) => set({ category: e.target.value })} /></label>
          <label className="field" style={{ flex: 2 }}><span>Description</span><input value={c.description} onChange={(e) => set({ description: e.target.value })} /></label>
          <datalist id="snip-cats">{categories.map((x) => <option key={x} value={x} />)}</datalist>
        </div>
        <label className="field"><span>Texte envoyé au terminal</span><textarea className="mono" rows={8} spellCheck={false} value={c.command} onChange={(e) => set({ command: e.target.value })} /></label>
        <label className="check"><input type="checkbox" checked={c.enter} onChange={(e) => set({ enter: e.target.checked })} /> Valider avec Entrée (la commande s'exécute aussitôt)</label>
        <p className="muted small">
          Variables : {"{host} {port} {user} {name} {date} {time}"}, et {"{?Libellé}"} pour une valeur demandée à l'envoi, par exemple {"{?Service}"}. {"${user}"} ou {"{{name}}"} restent inchangés.
          Un mot de passe enregistré n'est jamais envoyé.
        </p>
        {error && <div className="form-error">{error}</div>}
        <div className="modal-footer inline">
          <button type="button" className="btn" onClick={onClose}>Annuler</button>
          <button type="submit" className="btn primary" disabled={busy}>Enregistrer</button>
        </div>
      </form>
    </Modal>
  );
}

function AskForm({ title, labels, onSubmit, onClose }: { title: string; labels: string[]; onSubmit: (a: Record<string, string>) => void; onClose: () => void }) {
  return (
    <Modal title={title} onClose={onClose} width={420}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          const data = new FormData(e.currentTarget);
          onSubmit(Object.fromEntries(labels.map((l, i) => [l, String(data.get(`q${i}`) ?? "")])));
        }}
      >
        {labels.map((l, i) => (
          <label className="field" key={l}><span>{l}</span><input name={`q${i}`} type={sn.masked(l) ? "password" : "text"} autoComplete="off" autoFocus={i === 0} required /></label>
        ))}
        <div className="modal-footer inline">
          <button type="button" className="btn" onClick={onClose}>Annuler</button>
          <button type="submit" className="btn primary">Continuer</button>
        </div>
      </form>
    </Modal>
  );
}
