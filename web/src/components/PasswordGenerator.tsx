import { Copy, Dices, RefreshCw } from "lucide-react";
import { useState } from "react";
import { password, PASSWORD, phrase, PHRASE, strength, type Generated } from "../passgen";
import { copyText } from "./Dashboard";
import { Modal } from "./Modal";

type Mode = "password" | "phrase";

/** Générateur ; `onUse` : ouvert depuis un champ mot de passe. */
export function PasswordGenerator({ onUse, onClose, onToast }: { onUse?: (v: string) => void; onClose: () => void; onToast: (m: string) => void }) {
  const [mode, setMode] = useState<Mode>("password");
  const [pw, setPw] = useState(PASSWORD);
  const [ph, setPh] = useState(PHRASE);
  const generate = (m: Mode, a = pw, b = ph): { value?: Generated; error?: string } => {
    try {
      return { value: m === "password" ? password(a) : phrase(b) };
    } catch (e) {
      return { error: (e as Error).message };
    }
  };
  const [result, setResult] = useState(() => generate("password"));
  const changePw = (o: Partial<typeof pw>) => {
    const next = { ...pw, ...o };
    setPw(next);
    setResult(generate("password", next));
  };
  const changePh = (o: Partial<typeof ph>) => {
    const next = { ...ph, ...o };
    setPh(next);
    setResult(generate("phrase", pw, next));
  };
  const pick = (m: Mode) => {
    setMode(m);
    setResult(generate(m));
  };
  const value = result.value;
  const level = value ? strength(value.bits) : null;
  const check = (label: string, checked: boolean, onChange: (v: boolean) => void) => (
    <label className="check">
      <input type="checkbox" checked={checked} onChange={(e) => onChange(e.target.checked)} />
      {label}
    </label>
  );

  return (
    <Modal
      title="Générateur de mots de passe"
      icon={<Dices size={16} />}
      width={560}
      onClose={onClose}
      footer={
        <>
          <button type="button" className="btn" onClick={() => setResult(generate(mode))}>
            <RefreshCw size={14} /> Générer un autre
          </button>
          <button type="button" className="btn" disabled={!value} onClick={() => value && copyText(value.text, onToast, "Mot de passe", true)}>
            <Copy size={14} /> Copier
          </button>
          <div className="spacer" />
          <button type="button" className="btn" onClick={onClose}>{onUse ? "Annuler" : "Fermer"}</button>
          {onUse && (
            <button type="button" className="btn primary" disabled={!value} onClick={() => value && onUse(value.text)}>Utiliser</button>
          )}
        </>
      }
    >
      <div className="passgen">
        <div className="notes-mode" role="group" aria-label="Type de secret">
          <button type="button" className={`btn ${mode === "password" ? "primary" : ""}`} aria-pressed={mode === "password"} onClick={() => pick("password")}>Mot de passe</button>
          <button type="button" className={`btn ${mode === "phrase" ? "primary" : ""}`} aria-pressed={mode === "phrase"} onClick={() => pick("phrase")}>Phrase de passe</button>
        </div>
        <output className="passgen-result mono" aria-label="Résultat">{value?.text}</output>
        {result.error && <div className="form-error">{result.error}</div>}
        {value && level && (
          <div className="passgen-strength" data-level={level.level}>
            {[0, 1, 2, 3].map((i) => <span key={i} className={i <= level.level ? "on" : ""} />)}
            {Math.floor(value.bits)} bits d'entropie, {level.label}
          </div>
        )}
        {mode === "password" ? (
          <>
            <label className="field">
              <span>Longueur : {pw.length} caractères</span>
              <input type="range" min={6} max={128} value={pw.length} onChange={(e) => changePw({ length: Number(e.target.value) })} />
            </label>
            <div className="passgen-checks">
              {check("Minuscules", pw.lower, (lower) => changePw({ lower }))}
              {check("Majuscules", pw.upper, (upper) => changePw({ upper }))}
              {check("Chiffres", pw.digits, (digits) => changePw({ digits }))}
              {check("Symboles", pw.symbols, (symbols) => changePw({ symbols }))}
            </div>
            {check("Exclure les caractères ambigus (0 O o 1 l I)", pw.readable, (readable) => changePw({ readable }))}
          </>
        ) : (
          <>
            <div className="field-row">
              <label className="field grow">
                <span>Nombre de mots : {ph.words}</span>
                <input type="range" min={3} max={12} value={ph.words} onChange={(e) => changePh({ words: Number(e.target.value) })} />
              </label>
              <label className="field" style={{ width: 110 }}>
                <span>Séparateur</span>
                <input value={ph.separator} maxLength={3} onChange={(e) => changePh({ separator: e.target.value })} />
              </label>
            </div>
            <div className="passgen-checks">
              {check("Majuscule à chaque mot", ph.capitalize, (capitalize) => changePh({ capitalize }))}
              {check("Ajouter un chiffre", ph.digit, (digit) => changePh({ digit }))}
            </div>
            <p className="muted small">Mots tirés au hasard dans une liste française de 2048 mots sans accent.</p>
          </>
        )}
        <p className="muted small">Le tirage se fait dans votre navigateur ; rien n'est envoyé au serveur avant l'enregistrement.</p>
      </div>
    </Modal>
  );
}
