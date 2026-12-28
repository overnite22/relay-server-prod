/**
 * Vide le presse-papiers 30 s après la copie d'un secret, s'il contient encore
 * ce secret. Un navigateur ne lit le presse-papiers que dans une page active :
 * sinon l'effacement attend le retour sur Relay. S'il refuse la lecture, rien
 * n'est effacé (ce pourrait être autre chose) et l'utilisateur est prévenu.
 */
export function clearClipboardLater(secret: string, onToast: (m: string) => void, delay = 30_000) {
  const clear = async () => {
    try {
      if ((await navigator.clipboard.readText()) === secret) await navigator.clipboard.writeText("");
    } catch {
      onToast("Le navigateur refuse la lecture du presse-papiers : videz-le vous-même.");
    }
  };
  window.setTimeout(() => {
    if (document.hasFocus()) void clear();
    else window.addEventListener("focus", () => void clear(), { once: true });
  }, delay);
}
