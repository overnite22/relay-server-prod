import { AlertCircle, CheckCircle2, Loader2, Network, Power } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { api } from "../api";
import { endpoint, KindIcon } from "../kinds";
import { DEFAULT_PORTS, macOf, parsePorts, service, toolsApi, type PortResult } from "../nettools";
import type { Entry, EntryInput, PromptedCredentials } from "../types";
import { connectionStatusLabels } from "./ConnectionIndicator";
import { Modal } from "./Modal";

type Tool = "dns" | "ports" | "wol";

/** Outils réseau du serveur Relay sur l'hôte d'une entrée. */
export function NetToolsDialog({ entry, onClose, onToast }: { entry: Entry; onClose: () => void; onToast: (m: string) => void }) {
  const [tool, setTool] = useState<Tool>("dns");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [ports, setPorts] = useState(DEFAULT_PORTS);
  const [dns, setDns] = useState<Awaited<ReturnType<typeof toolsApi.dns>> | null>(null);
  const [scan, setScan] = useState<{ address: string; results: PortResult[] } | null>(null);
  const run = async (f: () => Promise<void>) => {
    setBusy(true);
    setError("");
    try {
      await f();
    } catch (e) {
      setError((e as Error).message);
    }
    setBusy(false);
  };
  const start = () =>
    run(async () => {
      if (tool === "dns") setDns(await toolsApi.dns(entry.id));
      else if (tool === "ports") setScan(await toolsApi.ports(entry.id, parsePorts(ports)));
      else onToast(`Paquet de réveil envoyé à ${entry.name} (${(await toolsApi.wake(entry.id)).mac})`);
    });
  const mac = macOf(entry);

  return (
    <Modal title="Outils réseau" icon={<Network size={16} />} width={640} onClose={onClose}
      footer={
        <>
          <span className="muted small">Exécuté depuis le serveur Relay et journalisé.</span>
          <div className="spacer" />
          <button type="button" className="btn" onClick={onClose}>Fermer</button>
          <button type="button" className="btn primary" disabled={busy || (tool === "wol" && !mac)} onClick={start}>
            {busy && <Loader2 size={14} className="spin" />} {tool === "wol" ? "Réveiller" : "Démarrer"}
          </button>
        </>
      }>
      <div className="connection-target">
        <KindIcon kind={entry.kind} size={22} />
        <div><strong>{entry.name}</strong><div className="muted mono">{endpoint(entry)}</div></div>
      </div>
      <div className="notes-mode" role="group" aria-label="Outil">
        {([["dns", "DNS"], ["ports", "Ports"], ["wol", "Wake-on-LAN"]] as [Tool, string][]).map(([id, label]) => (
          <button key={id} type="button" className={`btn ${tool === id ? "primary" : ""}`} aria-pressed={tool === id}
            onClick={() => { setTool(id); setError(""); }}>{label}</button>
        ))}
      </div>
      {error && <div className="form-error" role="alert">{error}</div>}
      {tool === "dns" && (
        <table className="tool-table">
          <thead><tr><th>Type</th><th>Adresse</th><th>Nom inverse</th></tr></thead>
          <tbody>
            {dns?.answers.map((a) => (
              <tr key={a.address}>
                <td>{a.address.includes(":") ? "AAAA" : "A"}</td>
                <td className="mono">{a.address}</td>
                <td>{a.names.join(", ") || <em className="muted">aucun</em>}</td>
              </tr>
            ))}
            {!dns && <tr><td colSpan={3} className="muted">Résolution du nom de l'hôte par le serveur Relay.</td></tr>}
          </tbody>
        </table>
      )}
      {tool === "ports" && (
        <>
          <form onSubmit={(e) => { e.preventDefault(); if (!busy) void start(); }}>
            <label className="field">
              <span>Ports à tester (100 au plus ; plages acceptées : 8000-8010)</span>
              <input value={ports} onChange={(e) => setPorts(e.target.value)} spellCheck={false} />
            </label>
          </form>
          <table className="tool-table">
            <thead><tr><th>Port</th><th>Service</th><th>État</th><th>Temps</th></tr></thead>
            <tbody>
              {scan?.results.map((r) => (
                <tr key={r.port}>
                  <td className="mono">{r.port}</td>
                  <td>{service(r.port)}</td>
                  <td className={`port-${r.status === "reachable" ? "open" : r.status === "refused" ? "closed" : "silent"}`}>
                    {r.status === "reachable" ? "ouvert" : r.status === "refused" ? "fermé (connexion refusée)" : r.status === "timeout" ? "pas de réponse (filtré ou hôte absent)" : connectionStatusLabels[r.status]}
                  </td>
                  <td className="muted">{r.status === "timeout" ? "" : `${r.durationMs || "< 1"} ms`}</td>
                </tr>
              ))}
              {!scan && <tr><td colSpan={4} className="muted">Aucun test lancé.</td></tr>}
            </tbody>
          </table>
          {scan && <p className="muted small">Adresse testée : <span className="mono">{scan.address}</span></p>}
        </>
      )}
      {tool === "wol" && (
        <>
          <table className="props">
            <tbody>
              <tr><th>Adresse MAC</th><td className="mono">{mac || <em className="muted">à renseigner dans l'entrée, section Réseau</em>}</td></tr>
              <tr><th>Diffusion</th><td className="mono">{(entry.settings.wolBroadcast as string) || "255.255.255.255"}</td></tr>
            </tbody>
          </table>
          <WakeHint />
        </>
      )}
    </Modal>
  );
}

function WakeHint() {
  return (
    <p className="muted small">
      Le paquet part du serveur Relay. Dans un conteneur Docker en réseau « bridge », la diffusion ne sort pas de la machine : utilisez le
      réseau « host » (ou macvlan), ou réveillez la machine depuis Relay Desktop.
    </p>
  );
}

/** Section « Réseau » de la fenêtre d'une entrée. */
export function WakeSettings({ entry, onChange }: { entry: EntryInput; onChange: (o: Record<string, unknown>) => void }) {
  const s = entry.settings;
  const mac = (s.mac as string) ?? "";
  return (
    <>
      <h3>Réseau</h3>
      <div className="field-row">
        <label className="field grow">
          <span>Adresse MAC (Wake-on-LAN)</span>
          <input className="mono" value={mac} placeholder="ex. AA:BB:CC:DD:EE:FF" spellCheck={false}
            onChange={(e) => onChange({ mac: e.target.value || undefined, ...(e.target.value ? {} : { wakeBeforeOpen: undefined }) })} />
        </label>
        <label className="field grow">
          <span>Adresse de diffusion</span>
          <input className="mono" value={(s.wolBroadcast as string) ?? ""} placeholder="par défaut : 255.255.255.255" spellCheck={false}
            onChange={(e) => onChange({ wolBroadcast: e.target.value || undefined })} />
        </label>
      </div>
      {entry.kind !== "web" && (
        <label className="check">
          <input type="checkbox" checked={s.wakeBeforeOpen === true} disabled={!mac} onChange={(e) => onChange({ wakeBeforeOpen: e.target.checked || undefined })} />
          Réveiller, puis attendre que le port réponde avant d'ouvrir
        </label>
      )}
      <WakeHint />
    </>
  );
}

export interface WakeItem {
  entry: Entry;
  record: boolean;
  prompted?: PromptedCredentials;
}

const RESEND = 15_000;
const LIMIT = 300_000;

/** Attente du démarrage des machines avant d'ouvrir leur session. */
export function WakeDialog({ items, onReady, onClose }: { items: WakeItem[]; onReady: (item: WakeItem) => void; onClose: () => void }) {
  return (
    <Modal title="Réveil en cours" icon={<Power size={16} />} width={520} onClose={onClose}
      footer={
        <>
          <div className="spacer" />
          <button type="button" className="btn" onClick={onClose}>Annuler</button>
          <button type="button" className="btn primary" onClick={() => items.forEach(onReady)}>Ouvrir maintenant</button>
        </>
      }>
      {items.map((item) => <WakeLine key={item.entry.id} item={item} onReady={onReady} />)}
      <p className="muted small">La session s'ouvrira dès que le port répondra ; le paquet de réveil est renvoyé toutes les 15 secondes.</p>
    </Modal>
  );
}

function WakeLine({ item, onReady }: { item: WakeItem; onReady: (item: WakeItem) => void }) {
  const [line, setLine] = useState(`vérification du port ${item.entry.port}…`);
  const [error, setError] = useState("");
  const ready = useRef(onReady);
  ready.current = onReady;
  useEffect(() => {
    const ctl = new AbortController();
    const wait = async () => {
      const start = Date.now();
      let sent = 0;
      while (!ctl.signal.aborted) {
        const t = await api.testConnection(item.entry.id, ctl.signal);
        if (ctl.signal.aborted) return;
        if (t.status === "reachable") return ready.current(item);
        if (Date.now() - start > LIMIT) throw new Error(`le port ${item.entry.port} ne répond pas après ${LIMIT / 1000} s`);
        if (!sent || Date.now() - sent > RESEND) {
          await toolsApi.wake(item.entry.id);
          sent = Date.now();
        }
        setLine(`réveil envoyé, attente du port ${item.entry.port} (${Math.round((Date.now() - start) / 1000)} s)`);
        await new Promise((r) => window.setTimeout(r, 1500));
      }
    };
    // Après le montage, y compris sous StrictMode.
    queueMicrotask(() => {
      if (!ctl.signal.aborted) wait().catch((e: Error) => !ctl.signal.aborted && setError(e.message));
    });
    return () => ctl.abort();
  }, [item]);
  return (
    <div className={`connection-status ${error ? "failed" : ""}`} role="status">
      {error ? <AlertCircle size={18} /> : line.startsWith("réveil") ? <Loader2 size={18} className="spin" /> : <CheckCircle2 size={18} />}
      <span><strong>{item.entry.name}</strong> : {error || line}</span>
    </div>
  );
}
