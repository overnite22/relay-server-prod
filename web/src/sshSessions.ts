// Sessions SSH connectées de cette fenêtre, pour y envoyer des extraits.
export interface SshSession {
  key: string;
  name: string;
  /** Appuie et relâche chaque touche (keysym X11). */
  type: (keysyms: number[]) => void;
  focus: () => void;
}

const open = new Map<string, SshSession>();
const listeners = new Set<() => void>();
let snapshot: SshSession[] = [];

const changed = () => {
  snapshot = [...open.values()];
  listeners.forEach((l) => l());
};

/** Déclare une session connectée ; la fonction rendue la retire. */
export function registerSsh(s: SshSession): () => void {
  open.set(s.key, s);
  changed();
  return () => {
    if (open.get(s.key) === s) open.delete(s.key);
    changed();
  };
}

export const sshSessions = () => snapshot;
export const subscribeSsh = (l: () => void) => {
  listeners.add(l);
  return () => void listeners.delete(l);
};
