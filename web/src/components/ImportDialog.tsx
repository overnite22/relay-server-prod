import { AlertTriangle, Download, FileUp, Loader2 } from "lucide-react";
import { useState } from "react";
import { exportInventory, importApi, type ImportFormat, type ImportParse } from "../api";
import { CredentialIcon, FolderIcon, KINDS, KindIcon } from "../kinds";
import type { ImportPlan, Kind } from "../types";
import { Modal } from "./Modal";

const FORMATS: Record<ImportFormat, { label: string; accept: string; hint: string }> = {
  rdm: { label: "Remote Desktop Manager (.rdm)", accept: ".rdm,.xml", hint: "Dans RDM : Fichier → Exporter → Exporter toutes les entrées, format .rdm, sans protection par mot de passe." },
  mremoteng: { label: "mRemoteNG (confCons.xml)", accept: ".xml", hint: "Fichier confCons.xml (dossier %APPDATA%\\mRemoteNG). Les mots de passe sont déchiffrés et rangés dans le coffre ; mot de passe maître demandé si le fichier est protégé." },
  putty: { label: "Sessions PuTTY (.reg)", accept: ".reg", hint: "regedit → HKEY_CURRENT_USER\\Software\\SimonTatham\\PuTTY\\Sessions → Exporter. Les clés .ppk référencées sont seulement mentionnées en note." },
  csv: { label: "CSV générique", accept: ".csv,.txt,.tsv", hint: "Une ligne par entrée ; séparateur, en-tête et correspondance des colonnes réglables ci-dessous. Dossier au format « A/B/C »." },
  keepass: { label: "KeePass 2 (XML non chiffré)", accept: ".xml", hint: "KeePass : Fichier → Exporter → KeePass XML (2.x). Les entrées deviennent des identifiants du coffre." },
  bitwarden: { label: "Bitwarden / Vaultwarden (JSON non chiffré)", accept: ".json", hint: "Bitwarden : Outils → Exporter le coffre → format .json (non chiffré). Les éléments de connexion et clés SSH deviennent des identifiants." },
};
const CSV_FIELDS: [string, string][] = [["", "(ignorée)"], ["name", "Nom"], ["kind", "Protocole"], ["host", "Hôte"], ["port", "Port"], ["username", "Utilisateur"], ["password", "Mot de passe"], ["domain", "Domaine"], ["folder", "Dossier"], ["notes", "Notes"], ["url", "URL"]];

function ExportPane({ admin, onBackup }: { admin: boolean; onBackup: () => void }) {
  const [format, setFormat] = useState<"csv" | "json">("csv");
  const [secrets, setSecrets] = useState(false);
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState("");
  const run = async () => {
    if (secrets && !window.confirm("ATTENTION : le fichier contiendra TOUS les mots de passe, clés et secrets TOTP EN CLAIR.\nQuiconque l'obtient accède à vos serveurs. Continuer ?")) return;
    setBusy(true);
    setMsg("");
    try {
      const { blob, name } = await exportInventory(format, secrets);
      const a = document.createElement("a");
      a.href = URL.createObjectURL(blob);
      a.download = name;
      a.click();
      setTimeout(() => URL.revokeObjectURL(a.href), 1000);
      setMsg(`Export téléchargé : ${name}`);
    } catch (e) {
      setMsg((e as Error).message);
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="import">
      <p className="muted" style={{ marginTop: 0 }}>
        Inventaire lisible (dossiers, entrées, réglages, identifiants) au format CSV ou JSON. Les identifiants sont exportés <b>sans leurs secrets</b> par défaut. Pour une copie
        complète et chiffrée, utilisez plutôt la{" "}
        <a href="#" onClick={(e) => (e.preventDefault(), onBackup())}>
          sauvegarde chiffrée
        </a>
        .
      </p>
      <div className="field-row">
        <label className="field">
          <span>Format</span>
          <select value={format} onChange={(e) => setFormat(e.target.value as "csv" | "json")}>
            <option value="csv">CSV (une ligne par entrée)</option>
            <option value="json">JSON (inventaire complet)</option>
          </select>
        </label>
      </div>
      <label className="check" title={admin ? "" : "Réservé aux administrateurs (compte local administrateur ou RELAY_ADMIN_USERS)"}>
        <input type="checkbox" checked={secrets} disabled={!admin} onChange={(e) => setSecrets(e.target.checked)} /> Inclure les mots de passe {admin ? "" : "(administrateurs uniquement)"}
      </label>
      {secrets && (
        <div className="import-warn danger">
          <AlertTriangle size={14} /> Les mots de passe, clés privées et secrets TOTP seront écrits EN CLAIR dans le fichier. Supprimez-le dès qu'il n'est plus utile.
        </div>
      )}
      <div className="field-row">
        <button className="btn primary" onClick={run} disabled={busy}>
          {busy ? <Loader2 size={14} className="spin" /> : <Download size={14} />} Exporter
        </button>
        {msg && <span className="muted">{msg}</span>}
      </div>
    </div>
  );
}

export function ImportDialog({ admin, onBackup, onDone, onClose }: { admin: boolean; onBackup: () => void; onDone: (rootId: string, msg: string) => Promise<void>; onClose: () => void }) {
  const [tab, setTab] = useState<"import" | "export">("import");
  const [format, setFormat] = useState<ImportFormat>("rdm");
  const [opt, setOpt] = useState<ImportParse>({});
  const [file, setFile] = useState<File | null>(null);
  const [plan, setPlan] = useState<ImportPlan | null>(null);
  const [folder, setFolder] = useState("Import RDM");
  const [sshDefault, setSshDefault] = useState("");
  const [rdpDefault, setRdpDefault] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  const analyse = async (f: File | null, fmt: ImportFormat, o: ImportParse) => {
    setFile(f);
    setPlan(null);
    setError("");
    if (!f) return;
    setBusy(true);
    try {
      const pl = await importApi.preview(fmt, f, o);
      setPlan(pl);
      // Suggestions : la clé SSH pour le SSH, un compte avec domaine pour le RDP.
      setSshDefault(pl.credentials.find((c) => /cl[ée]|ssh|key/i.test(c.name))?.name ?? "");
      setRdpDefault(pl.credentials.find((c) => c.domain)?.name ?? "");
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  };
  const pick = (f: File | null) => analyse(f, format, opt);
  const changeOpt = (o: ImportParse) => {
    setOpt(o);
    if (file && format !== "mremoteng") void analyse(file, format, o);
  };

  const apply = async () => {
    if (!file) return;
    setBusy(true);
    setError("");
    try {
      const r = await importApi.apply(format, file, opt, folder, { ssh: sshDefault, rdp: rdpDefault });
      await onDone(r.rootId, `Import terminé : ${r.entries} entrée(s), ${r.credentials} identifiant(s), ${r.folders} dossier(s)`);
    } catch (e) {
      setError((e as Error).message);
      setBusy(false);
    }
  };

  const counts = plan?.entries.reduce<Partial<Record<Kind, number>>>((m, e) => ({ ...m, [e.kind]: (m[e.kind] ?? 0) + 1 }), {}) ?? {};

  return (
    <Modal
      title="Importer / exporter"
      icon={<FileUp size={16} />}
      onClose={onClose}
      width={900}
      height={680}
      footer={
        <>
          {error && <span className="form-error">{error}</span>}
          <div className="spacer" />
          <button className="btn" onClick={onClose}>
            {tab === "export" ? "Fermer" : "Annuler"}
          </button>
          {tab === "import" && (
            <button className="btn primary" onClick={apply} disabled={!plan || busy || !(plan.entries.length || plan.credentials.length)}>
              {busy && plan ? <Loader2 size={14} className="spin" /> : null} Importer
            </button>
          )}
        </>
      }
    >
      <div className="field-row" role="tablist">
        <button className={"btn" + (tab === "import" ? " primary" : "")} role="tab" onClick={() => setTab("import")}>
          <FileUp size={14} /> Importer
        </button>
        <button className={"btn" + (tab === "export" ? " primary" : "")} role="tab" onClick={() => setTab("export")}>
          <Download size={14} /> Exporter
        </button>
      </div>
      {tab === "export" && <ExportPane admin={admin} onBackup={onBackup} />}
      {tab === "import" && (
      <div className="import">
        <div className="field-row">
          <label className="field grow">
            <span>Format</span>
            <select
              aria-label="Format d'import"
              value={format}
              onChange={(e) => {
                const f = e.target.value as ImportFormat;
                setFormat(f);
                setOpt({});
                setFile(null);
                setPlan(null);
                setError("");
                setFolder("Import " + FORMATS[f].label.replace(/ \(.*$/, "").replace(/ \/.*$/, ""));
              }}
            >
              {(Object.keys(FORMATS) as ImportFormat[]).map((f) => (
                <option key={f} value={f}>
                  {FORMATS[f].label}
                </option>
              ))}
            </select>
          </label>
        </div>
        <p className="muted" style={{ marginTop: 0 }}>
          {FORMATS[format].hint} Le fichier n'est pas conservé ; rien n'est créé avant d'avoir cliqué sur « Importer ».
        </p>
        <div className="field-row">
          <label className="field grow">
            <span>Fichier à importer</span>
            <input key={format} type="file" accept={FORMATS[format].accept} onChange={(e) => pick(e.target.files?.[0] ?? null)} />
          </label>
          <label className="field" style={{ width: 260 }}>
            <span>{format === "keepass" || format === "bitwarden" ? "Dossier d'import (préfixe des identifiants)" : "Dossier de destination (créé)"}</span>
            <input value={folder} onChange={(e) => setFolder(e.target.value)} />
          </label>
        </div>
        {format === "mremoteng" && (
          <div className="field-row">
            <label className="field grow">
              <span>Mot de passe maître (seulement si le fichier est protégé)</span>
              <input type="password" autoComplete="off" value={opt.password ?? ""} onChange={(e) => setOpt({ ...opt, password: e.target.value })} />
            </label>
            <button className="btn" disabled={!file || busy} onClick={() => analyse(file, format, opt)}>
              Analyser
            </button>
          </div>
        )}
        {(format === "keepass" || format === "bitwarden") && (
          <label className="check">
            <input type="checkbox" checked={!!opt.link} onChange={(e) => changeOpt({ ...opt, link: e.target.checked })} /> Créer aussi les entrées de connexion liées (URL ssh://, rdp://, vnc://, mstsc /v:, hôte:port connu)
          </label>
        )}
        {format === "csv" && (
          <div className="field-row">
            <label className="field">
              <span>Séparateur</span>
              <select aria-label="Séparateur" value={opt.sep ?? ""} onChange={(e) => changeOpt({ ...opt, sep: e.target.value })}>
                <option value="">Détection ({plan?.table?.separator === "\t" ? "tabulation" : plan?.table?.separator ?? "auto"})</option>
                <option value=";">Point-virgule ;</option>
                <option value=",">Virgule ,</option>
                <option value="tab">Tabulation</option>
                <option value="|">Barre |</option>
              </select>
            </label>
            <label className="field">
              <span>Première ligne</span>
              <select aria-label="En-tête" value={opt.header ?? ""} onChange={(e) => changeOpt({ ...opt, header: e.target.value as ImportParse["header"] })}>
                <option value="">Détection ({plan?.table ? (plan.table.header ? "en-tête" : "données") : "auto"})</option>
                <option value="yes">En-tête</option>
                <option value="no">Données</option>
              </select>
            </label>
          </div>
        )}
        {format === "csv" && plan?.table && (
          <div className="import-table" style={{ maxHeight: 220 }}>
            <table>
              <thead>
                <tr>
                  {plan.table.columns.map((c, i) => (
                    <th key={i}>
                      <div className="small muted">{c}</div>
                      <select
                        aria-label={`Colonne ${i + 1}`}
                        value={plan.table!.mapping[i] ?? ""}
                        onChange={(e) => {
                          const m = [...plan.table!.mapping];
                          m[i] = e.target.value;
                          changeOpt({ ...opt, map: m });
                        }}
                      >
                        {CSV_FIELDS.map(([v, l]) => (
                          <option key={v} value={v}>
                            {l}
                          </option>
                        ))}
                      </select>
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {plan.table.sample.map((r, i) => (
                  <tr key={i}>
                    {r.map((v, j) => (
                      <td key={j} className="small">
                        {v}
                      </td>
                    ))}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        {busy && !plan && (
          <div className="muted">
            <Loader2 size={14} className="spin" /> Analyse du fichier…
          </div>
        )}
        {plan && (
          <>
            <div className="stats" style={{ marginTop: 0 }}>
              <div className="stat">
                <FolderIcon size={20} />
                <div>
                  <div className="stat-n">{plan.folders.length}</div>
                  <div className="stat-l">Dossiers</div>
                </div>
              </div>
              {(Object.keys(counts) as Kind[]).map((k) => (
                <div className="stat" key={k}>
                  <KindIcon kind={k} size={20} />
                  <div>
                    <div className="stat-n">{counts[k]}</div>
                    <div className="stat-l">{KINDS[k].label}</div>
                  </div>
                </div>
              ))}
              <div className="stat">
                <CredentialIcon size={20} />
                <div>
                  <div className="stat-n">{plan.credentials.length}</div>
                  <div className="stat-l">Identifiants</div>
                </div>
              </div>
            </div>
            {plan.credentials.length > 0 && (
              <div className="field-row">
                {(
                  [
                    ["SSH", sshDefault, setSshDefault],
                    ["RDP", rdpDefault, setRdpDefault],
                  ] as const
                ).map(([label, value, setter]) => (
                  <label className="field grow" key={label}>
                    <span>Identifiant pour les entrées {label} sans identifiant</span>
                    <select value={value} onChange={(e) => setter(e.target.value)}>
                      <option value="">Aucun</option>
                      {plan.credentials.map((c) => (
                        <option key={c.name} value={c.name}>
                          {c.name}
                        </option>
                      ))}
                    </select>
                  </label>
                ))}
              </div>
            )}
            {plan.warnings.map((w) => (
              <div key={w} className="import-warn">
                <AlertTriangle size={14} /> {w}
              </div>
            ))}
            <div className="import-table">
              <table>
                <thead>
                  <tr>
                    <th>Entrée</th>
                    <th>Dossier</th>
                    <th>Cible</th>
                    <th>Identifiant</th>
                  </tr>
                </thead>
                <tbody>
                  {plan.entries.map((e, i) => (
                    <tr key={i}>
                      <td>
                        <span className="cell-icon">
                          <KindIcon kind={e.kind} size={14} /> {e.name}
                        </span>
                      </td>
                      <td className="muted">{(e.path ?? []).join(" \\ ") || "(racine)"}</td>
                      <td className="mono small">{e.kind === "web" ? e.url : `${e.host}:${e.port}`}</td>
                      <td className="muted">{e.credential || e.username || "—"}</td>
                    </tr>
                  ))}
                  {plan.credentials.map((c, i) => (
                    <tr key={"c" + i}>
                      <td>
                        <span className="cell-icon">
                          <CredentialIcon size={14} /> {c.name}
                        </span>
                      </td>
                      <td className="muted">{c.path?.length ? `Coffre / ${c.path.join(" / ")}` : "Coffre"}</td>
                      <td className="mono small">{c.domain ? `${c.domain}\\${c.username}` : c.username}</td>
                      <td className="muted">{[c.hasPassword ? "mot de passe importé" : c.encryptedSecret ? "mot de passe à ressaisir" : "", c.hasPrivateKey ? "clé privée" : "", c.hasTotp ? "TOTP" : ""].filter(Boolean).join(", ") || "—"}</td>
                    </tr>
                  ))}
                  {plan.skipped.map((s, i) => (
                    <tr key={"s" + i} className="skipped">
                      <td>{s.name}</td>
                      <td className="muted">{s.type}</td>
                      <td colSpan={2} className="muted">
                        Ignorée : {s.reason}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </>
        )}
      </div>
      )}
    </Modal>
  );
}
