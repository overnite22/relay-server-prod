import { KeyRound, Loader2, RefreshCw, Trash2, Undo2 } from "lucide-react";
import { useEffect, useState } from "react";
import { FolderIcon, KindIcon } from "../kinds";
import { trashApi, type Trash, type TrashItem } from "../trash";
import type { Kind } from "../types";
import { Confirm, Modal } from "./Modal";
import "./trash.css";

const KIND_LABELS = { entry: "Entrée", folder: "Dossier", credential: "Identifiant" };

function ItemIcon({ item }: { item: TrashItem }) {
  if (item.kind === "folder") return <FolderIcon size={15} />;
  if (item.kind === "credential") return <KeyRound size={15} color="#d29922" />;
  return <KindIcon kind={item.protocol as Kind} size={15} />;
}

const date = (s: string) => new Date(s).toLocaleString("fr-FR", { dateStyle: "short", timeStyle: "short" });

export function TrashDialog({ onChanged, onClose, onToast }: { onChanged: () => Promise<void>; onClose: () => void; onToast: (m: string) => void }) {
  const [trash, setTrash] = useState<Trash | null>(null);
  const [filter, setFilter] = useState("");
  const [days, setDays] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [confirm, setConfirm] = useState<{ title: string; message: string; label: string; action: () => void } | null>(null);

  const show = (t: Trash) => {
    setTrash(t);
    setDays(String(t.retentionDays));
  };
  const run = async (action: () => Promise<void>) => {
    setBusy(true);
    setError("");
    try {
      await action();
    } catch (e) {
      setError((e as Error).message);
    }
    setBusy(false);
  };
  const load = () => run(async () => show(await trashApi.list()));
  useEffect(() => void load(), []);

  const restore = (item: TrashItem) =>
    run(async () => {
      const r = await trashApi.restore(item.id);
      show(await trashApi.list());
      await onChanged();
      onToast(`${r.name} : restauré${r.atRoot ? " à la racine (dossier d'origine disparu)" : ""}${r.detached ? " · synchronisation non reprise" : ""}`);
    });
  const remove = (item: TrashItem) =>
    setConfirm({
      title: "Supprimer définitivement",
      message: `Supprimer définitivement « ${item.name} »${item.kind === "folder" ? ` et son contenu (${item.detail})` : ""} ? Il ne pourra plus être restauré.`,
      label: "Supprimer définitivement",
      action: () => run(async () => {
        await trashApi.remove(item.id);
        show(await trashApi.list());
      }),
    });
  const empty = () =>
    setConfirm({
      title: "Vider la corbeille",
      message: `Supprimer définitivement les ${trash?.items.length} élément(s) de la corbeille, pour tous les utilisateurs ? Ils ne pourront plus être restaurés.`,
      label: "Vider la corbeille",
      action: () => run(async () => {
        const { deleted } = await trashApi.empty();
        show(await trashApi.list());
        onToast(`Corbeille vidée : ${deleted} élément(s) supprimé(s)`);
      }),
    });
  const saveDays = () => {
    const n = Number(days);
    if (!/^\d+$/.test(days.trim()) || n > 3650) return setError("Durée de conservation : nombre de jours attendu (0 à 3650, 0 = jamais).");
    const apply = () => run(async () => {
      show(await trashApi.setRetention(n));
      onToast(n ? `Purge automatique après ${n} jour(s)` : "Purge automatique désactivée");
    });
    const limit = Date.now() - n * 86_400_000;
    const lost = n ? (trash?.items ?? []).filter((i) => Date.parse(i.deletedAt) < limit).length : 0;
    if (!lost) return void apply();
    setConfirm({
      title: "Durée de conservation",
      message: `${lost} élément(s) dépassent déjà ${n} jour(s) : ils seront supprimés définitivement tout de suite.`,
      label: "Appliquer",
      action: () => void apply(),
    });
  };

  const q = filter.trim().toLowerCase();
  const rows = (trash?.items ?? []).filter((i) => !q || [i.name, i.detail, i.origin, i.deletedBy, KIND_LABELS[i.kind]].some((v) => v.toLowerCase().includes(q)));
  return (
    <Modal title="Corbeille" icon={<Trash2 size={16} />} onClose={() => !confirm && onClose()} width={1040} height={620}
      footer={
        <>
          {error && <span className="form-error" role="alert">{error}</span>}
          <span className="muted small">{trash ? `${rows.length} élément(s)` : ""}</span>
          <div className="spacer" />
          <button className="btn danger" disabled={busy || !trash?.items.length} onClick={empty}><Trash2 size={14} /> Vider la corbeille</button>
          <button className="btn" onClick={onClose}>Fermer</button>
        </>
      }
    >
      <div className="trash-body">
      <div className="trash-tools">
        <input placeholder="Rechercher dans la corbeille…" aria-label="Rechercher dans la corbeille" value={filter} onChange={(e) => setFilter(e.target.value)} />
        <button className="btn small" onClick={load} disabled={busy}>{busy ? <Loader2 size={14} className="spin" /> : <RefreshCw size={14} />} Actualiser</button>
        <div className="spacer" />
        <form onSubmit={(e) => { e.preventDefault(); saveDays(); }}>
          <label>
            Purge automatique après <input type="number" min={0} max={3650} aria-label="Jours de conservation" value={days} onChange={(e) => setDays(e.target.value)} /> jours (0 = jamais)
          </label>
          <button className="btn small" disabled={busy || !trash || days === String(trash.retentionDays)}>Appliquer</button>
        </form>
      </div>
      <div className="trash-table">
        <table>
          <thead><tr><th>Nom</th><th>Détail</th><th>Emplacement d'origine</th><th>Supprimé le</th><th>Par</th><th>Purge le</th><th /></tr></thead>
          <tbody>
            {rows.map((i) => (
              <tr key={i.id}>
                <td><span className="trash-name" title={KIND_LABELS[i.kind]}><ItemIcon item={i} /> {i.name}</span></td>
                <td className="muted">{i.detail}{i.attachments > 0 && ` · ${i.attachments} pièce(s) jointe(s)`}</td>
                <td className="muted">
                  {i.kind === "credential" ? "Coffre" : i.origin || "(racine)"}
                  {!i.originExists && <span className="badge" title="Ce dossier n'existe plus : l'élément sera restauré à la racine">dossier disparu</span>}
                </td>
                <td className="nowrap">{date(i.deletedAt)}</td>
                <td className="muted">{i.deletedBy || "—"}</td>
                <td className="nowrap muted">{i.expiresAt ? new Date(i.expiresAt).toLocaleDateString("fr-FR") : "jamais"}</td>
                <td className="nowrap trash-actions">
                  <button className="btn small primary" disabled={busy} onClick={() => restore(i)}><Undo2 size={13} /> Restaurer</button>
                  <button className="btn small danger" disabled={busy} title="Supprimer définitivement" aria-label={`Supprimer définitivement ${i.name}`} onClick={() => remove(i)}><Trash2 size={13} /></button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
        {trash && !rows.length && <div className="tree-empty">{trash.items.length ? "Aucun résultat" : "La corbeille est vide"}</div>}
      </div>
      </div>
      {confirm && <Confirm danger title={confirm.title} message={confirm.message} confirmLabel={confirm.label} onConfirm={confirm.action} onClose={() => setConfirm(null)} />}
    </Modal>
  );
}
