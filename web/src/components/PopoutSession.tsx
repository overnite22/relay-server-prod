// Session ouverte dans sa propre fenêtre de navigateur (route /session) :
// l'onglet est lu chez la fenêtre principale qui l'a ouverte, puis la session se
// connecte par le même mécanisme qu'un onglet.
import { useEffect, useState } from "react";
import type { SessionTab } from "../types";
import { PveSessionView } from "./PveSessionView";
import { SessionView } from "./SessionView";

type Store = { __relayPopouts?: Record<string, SessionTab> };

function takeTab(): SessionTab | null {
  const nonce = location.hash.slice(1);
  try {
    return (window.opener as Store | null)?.__relayPopouts?.[nonce] ?? null;
  } catch {
    return null;
  }
}

export function PopoutSession() {
  const [tab] = useState(takeTab);
  const [message, setMessage] = useState("");
  useEffect(() => {
    document.title = tab ? `${tab.name} - Relay` : "Relay";
    // Lu une seule fois : l'ouvreur oublie l'onglet (identifiants saisis compris).
    const nonce = location.hash.slice(1);
    try {
      delete (window.opener as Store | null)?.__relayPopouts?.[nonce];
    } catch {
      // Ouvreur fermé ou d'une autre origine.
    }
  }, [tab]);
  useEffect(() => {
    if (!message) return;
    const t = setTimeout(() => setMessage(""), 4000);
    return () => clearTimeout(t);
  }, [message]);
  if (!tab) {
    return (
      <div className="popout-empty">
        Session indisponible : rouvrez-la depuis la fenêtre principale de Relay (menu de l'onglet « Ouvrir dans une nouvelle fenêtre »).
      </div>
    );
  }
  const reattach = () => {
    window.opener?.postMessage({ type: "relay-reattach", tab }, location.origin);
    window.close();
  };
  const fullScreen = () => {
    if (document.fullscreenElement) void document.exitFullscreen();
    else void document.documentElement.requestFullscreen().catch(() => setMessage("Plein écran refusé par le navigateur"));
  };
  return (
    <div className="popout">
      <div className="popout-bar">
        <span>{tab.name}</span>
        {message && <em>{message}</em>}
        <button className="btn" onClick={fullScreen}>Plein écran</button>
        {window.opener && <button className="btn primary" onClick={reattach}>Rattacher à la fenêtre principale</button>}
      </div>
      <div className="popout-body">
        {tab.kind === "pve" ? <PveSessionView tab={tab} active onToast={setMessage} /> : <SessionView tab={tab} active onToast={setMessage} />}
      </div>
    </div>
  );
}
