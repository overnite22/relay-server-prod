import { Copy, Eye, EyeOff, History, RotateCcw, Trash2 } from "lucide-react";
import { useEffect, useState } from "react";
import { req } from "../api";
import type { Credential } from "../types";
import { copyText } from "./Dashboard";
import { Confirm, Modal } from "./Modal";

type Field = "password" | "privateKey" | "passphrase" | "totp";

interface Version {
  id: string;
  username: string;
  domain: string;
  hasPassword: boolean;
  hasPrivateKey: boolean;
  hasPassphrase: boolean;
  hasTotp: boolean;
  changed: Field[] | null;
  author: string;
  createdAt: string;
}

const FIELDS: { id: Field; label: string; has: keyof Version }[] = [
  { id: "password", label: "Mot de passe", has: "hasPassword" },
  { id: "privateKey", label: "Clé privée SSH", has: "hasPrivateKey" },
  { id: "passphrase", label: "Phrase secrète de la clé", has: "hasPassphrase" },
  { id: "totp", label: "Secret TOTP", has: "hasTotp" },
];

const path = (id: string) => `/api/credentials/${encodeURIComponent(id)}/history`;
const historyApi = {
  list: (id: string) => req<Version[]>("GET", path(id)),
  reveal: (id: string, version: string, field: Field) => req<{ value: string }>("POST", `${path(id)}/${encodeURIComponent(version)}/reveal`, { field }),
  restore: (id: string, version: string) => req<Credential>("POST", `${path(id)}/${encodeURIComponent(version)}/restore`),
  purge: (id: string) => req<void>("DELETE", path(id)),
};

const account = (v: { username: string; domain: string }) => (v.domain ? `${v.domain}\\${v.username}` : v.username || "—");

/** Anciennes versions d'un identifiant ; chaque secret affiché ou copié est journalisé. */
export function CredentialHistory({ cred, onRestored, onClose, onToast }: {
  cred: Credential;
  onRestored: (c: Credential) => Promise<void>;
  onClose: () => void;
  onToast: (m: string) => void;
}) {
  const [versions, setVersions] = useState<Version[] | null>(null);
  const [error, setError] = useState("");
  const [shown, setShown] = useState<Record<string, string>>({});
  const [confirm, setConfirm] = useState<{ type: "restore"; version: Version } | { type: "purge" } | null>(null);
  useEffect(() => {
    historyApi.list(cred.id).then(setVersions, (e: Error) => setError(e.message));
  }, [cred.id]);

  const attempt = async (f: () => Promise<void>) => {
    setError("");
    try {
      await f();
    } catch (e) {
      setError((e as Error).message);
    }
  };
  const toggle = (v: Version, f: Field) => {
    const key = `${v.id}:${f}`;
    if (key in shown) setShown(({ [key]: _, ...rest }) => rest);
    else void attempt(async () => {
      const { value } = await historyApi.reveal(cred.id, v.id, f);
      setShown((s) => ({ ...s, [key]: value }));
    });
  };

  return (
    <Modal title={`Historique — ${cred.name}`} icon={<History size={16} />} width={720} height={540} onClose={confirm ? () => {} : onClose}
      footer={
        <>
          <button type="button" className="btn danger" disabled={!versions?.length} onClick={() => setConfirm({ type: "purge" })}>
            <Trash2 size={14} /> Effacer l'historique
          </button>
          <div className="spacer" />
          <button type="button" className="btn" onClick={onClose}>Fermer</button>
        </>
      }>
      <p className="muted small history-intro">
        Les 10 dernières versions sont gardées, chiffrées comme le coffre. Afficher ou copier un ancien secret est inscrit au journal d'activité.
      </p>
      {error && <div className="form-error" role="alert">{error}</div>}
      {versions?.length === 0 && <div className="tree-empty">Aucune ancienne version : elles apparaissent au premier changement d'un secret.</div>}
      {versions?.map((v) => (
        <section key={v.id} className="history-version">
          <header>
            <div>
              <strong>Remplacée le {new Date(v.createdAt).toLocaleString("fr-FR")}</strong>
              <div className="muted small">
                par {v.author || "inconnu"} · compte {account(v)} · changé : {FIELDS.filter((f) => v.changed?.includes(f.id)).map((f) => f.label[0].toLowerCase() + f.label.slice(1)).join(", ")}
              </div>
            </div>
            <button type="button" className="btn small" onClick={() => setConfirm({ type: "restore", version: v })}>
              <RotateCcw size={14} /> Restaurer
            </button>
          </header>
          {FIELDS.filter((f) => v[f.has]).map((f) => {
            const value = shown[`${v.id}:${f.id}`];
            return (
              <div key={f.id} className="history-secret">
                <span className="muted">{f.label}</span>
                <span className="mono">{value ?? "••••••••"}</span>
                <button type="button" className="icon-btn" title={value === undefined ? "Afficher" : "Masquer"} onClick={() => toggle(v, f.id)}>
                  {value === undefined ? <Eye size={14} /> : <EyeOff size={14} />}
                </button>
                <button type="button" className="icon-btn" title="Copier"
                  onClick={() => attempt(async () => copyText(value ?? (await historyApi.reveal(cred.id, v.id, f.id)).value, onToast, f.label, true))}>
                  <Copy size={14} />
                </button>
              </div>
            );
          })}
        </section>
      ))}
      {confirm?.type === "restore" && (
        <Confirm title="Restaurer cette version" confirmLabel="Restaurer" onClose={() => setConfirm(null)}
          message={<>Remettre le compte <b>{account(confirm.version)}</b> et ses secrets dans <b>{cred.name}</b> ? La version actuelle passera dans l'historique.</>}
          onConfirm={() => attempt(async () => {
            const saved = await historyApi.restore(cred.id, confirm.version.id);
            setShown({});
            await onRestored(saved);
            setVersions(await historyApi.list(cred.id));
            onToast("Version restaurée");
          })} />
      )}
      {confirm?.type === "purge" && (
        <Confirm title="Effacer l'historique" danger confirmLabel="Effacer" onClose={() => setConfirm(null)}
          message={<>Effacer définitivement les anciennes versions de <b>{cred.name}</b> ?</>}
          onConfirm={() => attempt(async () => {
            await historyApi.purge(cred.id);
            setShown({});
            setVersions([]);
            onToast("Historique effacé");
          })} />
      )}
    </Modal>
  );
}
