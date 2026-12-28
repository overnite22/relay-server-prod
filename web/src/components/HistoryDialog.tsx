import { History, Undo2 } from "lucide-react";
import { useEffect, useState } from "react";
import { historyApi, type Version, type VersionedType } from "../trash";
import { Confirm, Modal } from "./Modal";
import "./trash.css";

const date = (s: string) => new Date(s).toLocaleString("fr-FR", { dateStyle: "short", timeStyle: "short" });

export function HistoryDialog(p: { type: VersionedType; id: string; name: string; onRestored: () => Promise<void>; onClose: () => void; onToast: (m: string) => void }) {
  const [versions, setVersions] = useState<Version[] | null>(null);
  const [selected, setSelected] = useState<number | null>(null);
  const [all, setAll] = useState(false);
  const [asking, setAsking] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const load = async () => {
    try {
      const v = await historyApi.list(p.type, p.id);
      setVersions(v);
      setSelected(v[0]?.id ?? null);
    } catch (e) {
      setError((e as Error).message);
    }
  };
  useEffect(() => void load(), [p.type, p.id]);

  const version = versions?.find((v) => v.id === selected);
  const different = version?.fields.filter((f) => f.changed) ?? [];
  const fields = all ? (version?.fields ?? []).filter((f) => f.old || f.current) : different;
  const restore = async () => {
    if (!version) return;
    setBusy(true);
    setError("");
    try {
      await historyApi.restore(p.type, p.id, version.id);
      await p.onRestored();
      await load();
      p.onToast(`Version d'avant le ${date(version.at)} restaurée`);
    } catch (e) {
      setError((e as Error).message);
    }
    setBusy(false);
  };
  return (
    <Modal title={`Historique — ${p.name}`} icon={<History size={16} />} onClose={() => !asking && p.onClose()} width={980} height={600}
      footer={
        <>
          {error && <span className="form-error" role="alert">{error}</span>}
          <label className="check"><input type="checkbox" checked={all} onChange={(e) => setAll(e.target.checked)} /> Afficher aussi les champs identiques</label>
          <div className="spacer" />
          <button className="btn primary" disabled={busy || !different.length} onClick={() => setAsking(true)}><Undo2 size={14} /> Restaurer cette version</button>
          <button className="btn" onClick={p.onClose}>Fermer</button>
        </>
      }
    >
      <div className="versions">
        <ul className="versions-list" aria-label="Versions">
          {versions?.map((v) => (
            <li key={v.id}>
              <button className={v.id === selected ? "on" : ""} aria-pressed={v.id === selected} onClick={() => setSelected(v.id)}>
                <b>Avant le {date(v.at)}</b>
                <span className="muted small">{v.user || "—"}</span>
                <span className="small">{v.changed.join(", ")}</span>
              </button>
            </li>
          ))}
          {versions && !versions.length && <li className="tree-empty">Aucune modification enregistrée</li>}
        </ul>
        <div className="trash-table">
          {version && (
            <table>
              <thead><tr><th>Champ</th><th>Cette version</th><th>Version actuelle</th></tr></thead>
              <tbody>
                {fields.map((f) => (
                  <tr key={f.label} className={f.changed ? "changed" : ""}>
                    <td>{f.label}</td>
                    <td className="version-value">{f.old || "—"}</td>
                    <td className="version-value">{f.current || "—"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
          {version && !fields.length && <div className="tree-empty">Identique à la version actuelle (hors valeurs masquées)</div>}
          {versions && !versions.length && <div className="tree-empty">Les 20 dernières versions seront conservées ici à chaque modification. Les valeurs masquées et les secrets n'y figurent jamais.</div>}
        </div>
      </div>
      {asking && version && (
        <Confirm title="Restaurer cette version" confirmLabel="Restaurer"
          message={<>Remettre <b>{p.name}</b> dans son état d'avant le {date(version.at)} ({different.map((f) => f.label).join(", ")}) ? L'état actuel reste dans l'historique.</>}
          onConfirm={restore} onClose={() => setAsking(false)} />
      )}
    </Modal>
  );
}
