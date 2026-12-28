import {
  Activity,
  ChevronsDownUp,
  ChevronsUpDown,
  Copy,
  CopyX,
  Dices,
  CircleDot,
  Film,
  Smartphone,
  ExternalLink,
  FileUp,
  FolderPlus,
  FolderOpen,
  HardDrive,
  History,
  Info,
  KeyRound,
  LayoutDashboard,
  Moon,
  Pencil,
  Play,
  PlugZap,
  Plus,
  RefreshCw,
  Search,
  Star,
  Sun,
  Trash2,
  X,
  Zap,
  Columns2,
  Rows2,
  LayoutGrid,
  Square,
  AppWindow,
  SquareTerminal,
  Network,
  Power,
  Users,
  LogOut,
} from "lucide-react";
import * as layout from "./layout";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { api, entryInput, localAuthApi } from "./api";
import { AvailabilityView } from "./components/AvailabilityView";
import {UsersDialog,PasswordDialog} from "./components/UsersDialog";
import { BackupDialog } from "./components/BackupDialog";
import { WorkspacesDialog } from "./components/WorkspacesDialog";
import { FolderCredentialsDialog } from "./components/FolderCredentialsDialog";
import { InstallPWA } from "./components/InstallPWA";
import { AuditDialog } from "./components/AuditDialog";
import { DevicesDialog } from "./components/DevicesDialog";
import { canTestConnection } from "./components/ConnectionIndicator";
import { ConnectionTestDialog } from "./components/ConnectionTestDialog";
import { CommandView } from "./components/CommandView";
import { CredentialsDialog } from "./components/CredentialsDialog";
import { Dashboard, pathOf } from "./components/Dashboard";
import { DuplicatesDialog } from "./components/DuplicatesDialog";
import { EntryDialog, KindPicker } from "./components/EntryDialog";
import { ErrorBoundary } from "./components/ErrorBoundary";
import { ImportDialog } from "./components/ImportDialog";
import { PveSessionView } from "./components/PveSessionView";
import { SourcesDialog } from "./components/SourcesDialog";
import { HistoryDialog } from "./components/HistoryDialog";
import { TrashDialog } from "./components/TrashDialog";
import { folderContent } from "./trash";
import { Confirm, Modal } from "./components/Modal";
import { NetToolsDialog, WakeDialog, type WakeItem } from "./components/NetTools";
import { macOf, toolsApi, wakesFirst } from "./nettools";
import { PasswordGenerator } from "./components/PasswordGenerator";
import { NavTree, type Drag } from "./components/NavTree";
import { CredentialPrompt, FolderDialog } from "./components/Organize";
import { allTags, loadRecent, needsPrompt, promptDefaults, pushRecent, recallCredentials, rememberCredentials, saveRecent, type SearchFilters } from "./organize";
import { Ribbon, type RibbonTab } from "./components/Ribbon";
import { RecordingsDialog } from "./components/RecordingsDialog";
import { QuickConnectDialog } from "./components/QuickConnectDialog";
import { SessionView } from "./components/SessionView";
import { Snippets } from "./components/Snippets";
import { effectiveCredential } from "./credentials";
import type { Vars } from "./snippets";
import { FOLDER_COLOR, KINDS, KindIcon } from "./kinds";
import type { ConnectionTest, Credential, Entry, EntryInput, Kind, PromptedCredentials, QuickTarget, Selection, SessionTab, Tree, Workspace } from "./types";

const VAULT_NAME = "Homelab";
const canRecord = (entry: Entry) => ["ssh", "rdp", "vnc"].includes(entry.kind);

type Dialog =
  | { type: "kind"; folderId: string | null }
  | { type: "entry"; initial: EntryInput; id?: string; section?: "notes" }
  | { type: "folder"; parentId: string | null; id?: string; name?: string }
  | { type: "credentials" }
  | { type: "audit" }
  | { type: "passgen" }
  | { type: "nettools"; entry: Entry }
  | { type: "wake"; items: WakeItem[] }
  | { type: "backups" }
 | {type:"users"}
 | {type:"password"}
  | { type: "workspaces" }
  | { type: "folder-credentials"; id:string }
  | { type: "recordings" }
  | { type: "devices" }
  | { type: "connection-test"; entry: Entry }
  | { type: "quick"; initial?: QuickTarget; replaceKey?: string }
  | { type: "sources" }
  | { type: "trash" }
  | { type: "history"; target: "entry" | "folder"; id: string; name: string }
  | { type: "duplicates" }
  | { type: "import" }
  | { type: "about" }
  | { type: "prompt"; entry: Entry; record: boolean }
  | { type: "confirm"; title: string; message: React.ReactNode; action: () => void; label: string };

interface Menu {
  x: number;
  y: number;
  sel: Selection;
}

function loadSet(key: string): Set<string> {
  try {
    return new Set(JSON.parse(localStorage.getItem(key) ?? "[]"));
  } catch {
    return new Set();
  }
}

export default function App() {
  const [tree, setTree] = useState<Tree>({ folders: [], entries: [] });
  const [credentials, setCredentials] = useState<Credential[]>([]);
  const [me, setMe] = useState<{ user: string; version: string; canManageBackups: boolean; localAuth:boolean; isAdmin:boolean; admin?: boolean } | null>(null);
  const [connectionStatus, setConnectionStatus] = useState<Record<string, ConnectionTest>>({});
  const [fatal, setFatal] = useState("");
  const [selection, setSelection] = useState<Selection>({ type: "root" });
  const [multi, setMulti] = useState<string[]>([]); // sélection multiple d'entrées
  const searchRef = useRef<HTMLInputElement>(null);
  const [expanded, setExpanded] = useState<Set<string>>(() => loadSet("relay.expanded"));
  const [recent, setRecent] = useState<string[]>([]);
  const [search, setSearch] = useState("");
  const [filters, setFilters] = useState<SearchFilters>({ tag: "", kind: "" });
  const [navMode, setNavMode] = useState<"nav" | "fav" | "recent">("nav");
  const [tabs, setTabs] = useState<SessionTab[]>([]);
  const [activeTab, setActiveTab] = useState("dashboard");
  const [tiling, setTiling] = useState<layout.Tiling>(layout.TABS);
  const [snippets, setSnippets] = useState(false);
  const [dialog, setDialog] = useState<Dialog | null>(null);
  const [menu, setMenu] = useState<Menu | null>(null);
  const [toasts, setToasts] = useState<{ id: number; msg: string }[]>([]);
  const [theme, setTheme] = useState<"dark" | "light">(() => (localStorage.getItem("relay.theme") as "dark" | "light") ?? "dark");

  const toast = useCallback((msg: string) => {
    const id = Date.now() + Math.random();
    setToasts((t) => [...t, { id, msg }]);
    window.setTimeout(() => setToasts((t) => t.filter((x) => x.id !== id)), 3500);
  }, []);

  const reload = useCallback(async () => {
    const [t, c] = await Promise.all([api.tree(), api.credentials()]);
    setTree(t);
    setCredentials(c);
  }, []);

  useEffect(() => {
    api
      .me()
      .then(setMe)
      .then(reload)
      .catch((e) => setFatal(e.message));
  }, [reload]);

  useEffect(() => {
    document.documentElement.dataset.theme = theme;
    localStorage.setItem("relay.theme", theme);
  }, [theme]);
  useEffect(() => localStorage.setItem("relay.expanded", JSON.stringify([...expanded])), [expanded]);
  // Récents par utilisateur : chargés une fois l’utilisateur connu.
  const user = me?.user;
  useEffect(() => {
    if (user !== undefined) setRecent(loadRecent(user));
  }, [user]);
  useEffect(() => {
    if (user !== undefined) saveRecent(user, recent);
  }, [user, recent]);
  useEffect(() => {
    const close = () => setMenu(null);
    window.addEventListener("click", close);
    window.addEventListener("blur", close);
    return () => {
      window.removeEventListener("click", close);
      window.removeEventListener("blur", close);
    };
  }, []);

  useEffect(() => {
    if (!me) return;
    const controller = new AbortController();
    let timer = 0;
    const poll = async () => {
      try {
        const next = await api.connectionStatus(controller.signal);
        if (!controller.signal.aborted) setConnectionStatus(next);
      } catch {
        if (!controller.signal.aborted) setConnectionStatus({});
      } finally {
        if (!controller.signal.aborted) timer = window.setTimeout(poll, 15_000);
      }
    };
    void poll();
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [me]);

  const updateConnectionStatus = useCallback((result: ConnectionTest) => {
    setConnectionStatus((current) => ({ ...current, [result.address]: result }));
  }, []);

  const selectedEntry = selection.type === "entry" ? tree.entries.find((e) => e.id === selection.id) : undefined;
  const selectedFolderId =
    selection.type === "folder" ? selection.id : selection.type === "entry" ? (selectedEntry?.folderId ?? null) : null;

  // Entrées visées par les actions groupées (sélection multiple ou simple).
  const picked = multi.length > 1 ? tree.entries.filter((e) => multi.includes(e.id)) : selectedEntry ? [selectedEntry] : [];

  const select = (s: Selection) => {
    setSelection(s);
    setMulti([]);
    setActiveTab("dashboard");
  };

  const toggle = (id: string) =>
    setExpanded((cur) => {
      const n = new Set(cur);
      if (n.has(id)) n.delete(id);
      else n.add(id);
      return n;
    });

  // Déplie les dossiers parents d'une entrée sélectionnée (recherche, favoris…).
  const reveal = (folderId: string | null) =>
    setExpanded((cur) => {
      const n = new Set(cur);
      const byId = new Map(tree.folders.map((f) => [f.id, f]));
      for (let id = folderId, i = 0; id && i < 100; i++) {
        n.add(id);
        id = byId.get(id)?.parentId ?? null;
      }
      return n;
    });

  const wake = async (list: Entry[]) => {
    try {
      for (const e of list) await toolsApi.wake(e.id);
      toast(list.length > 1 ? `Paquet de réveil envoyé à ${list.length} machines` : `Paquet de réveil envoyé à ${list[0].name}`);
    } catch (err) {
      toast((err as Error).message);
    }
  };

  // Réveille la machine puis ouvre sa session ; plusieurs attentes partagent la fenêtre.
  const wakeThenOpen = (item: WakeItem) =>
    setDialog((d) => ({ type: "wake", items: [...(d?.type === "wake" ? d.items.filter((x) => x.entry.id !== item.entry.id) : []), item] }));

  const open = (e: Entry, record = false, prompted?: PromptedCredentials, awake = false) => {
    if (e.kind === "web") {
      setRecent((r) => pushRecent(r, e.id));
      window.open(e.url, "_blank", "noopener,noreferrer");
      return;
    }
    if (!awake && wakesFirst(e)) {
      wakeThenOpen({ entry: e, record, prompted });
      return;
    }
    if (!prompted && needsPrompt(tree, e)) {
      prompted = recallCredentials(e.id);
      if (!prompted) {
        setDialog({ type: "prompt", entry: e, record });
        return;
      }
    }
    setRecent((r) => pushRecent(r, e.id));
    const key = `${e.id}-${Date.now()}`;
    setTabs((t) => [...t, { key, entryId: e.id, name: e.name, kind: e.kind, record, prompted }]);
    setActiveTab(key);
  };

  const openQuick = (target: QuickTarget, token: string, replaceKey?: string) => {
    const key = crypto.randomUUID();
    const name = target.port ? `${target.host} · ${target.port}` : target.host;
    const tab: SessionTab = { key, entryId: "", name, kind: target.kind, record: target.record, quick: { target, token } };
    setTabs((current) => {
      if (!replaceKey || !current.some((item) => item.key === replaceKey)) return [...current, tab];
      return current.map((item) => item.key === replaceKey ? tab : item);
    });
    setActiveTab(key);
    setDialog(null);
  };

  // Entrées SSH visées : l'entrée, ou tout le contenu SSH d'un dossier (récursif).
  const sshTargets = (s: Selection): string[] => {
    if (s.type === "entry") {
      const e = tree.entries.find((x) => x.id === s.id);
      return e?.kind === "ssh" ? [e.id] : [];
    }
    const under = new Set<string | null>([s.type === "folder" ? s.id : null]);
    if (s.type === "root") return tree.entries.filter((e) => e.kind === "ssh").map((e) => e.id);
    let grew = true;
    while (grew) {
      grew = false;
      for (const f of tree.folders) if (under.has(f.parentId) && !under.has(f.id)) (under.add(f.id), (grew = true));
    }
    return tree.entries.filter((e) => e.kind === "ssh" && under.has(e.folderId)).map((e) => e.id);
  };

  const openCommand = (targets: string[]) => {
    const key = `cmd-${Date.now()}`;
    setTabs((t) => [...t, { key, entryId: "", name: "Commande", kind: "ssh", tool: "command", targets }]);
    setActiveTab(key);
  };

  const openAvailability = (folderId: string | null = null) => {
    const tab: SessionTab = { key: "availability", entryId: "", name: "Disponibilité", kind: "ssh", tool: "availability", scopeFolderId: folderId };
    setTabs((current) => current.some((item) => item.key === tab.key)
      ? current.map((item) => item.key === tab.key ? tab : item)
      : [...current, tab]);
    setActiveTab(tab.key);
  };

  const openWorkspace = (workspace: Workspace) => {
    const byID = new Map(tree.entries.map((entry) => [entry.id, entry]));
    const entries = workspace.entryIds
      .map((id) => byID.get(id))
      .filter((entry): entry is Entry => !!entry && entry.kind !== "web");
    if (!entries.length) {
      toast("Aucune entrée de cet espace n’est disponible.");
      return;
    }
    const next = entries.map((entry) => ({
      key: crypto.randomUUID(), entryId: entry.id, name: entry.name, kind: entry.kind,
    }));
    setTabs((current) => [...current, ...next]);
    setActiveTab(next[0].key);
    setDialog(null);
    if (entries.length !== workspace.entryIds.length) toast("Les entrées supprimées ont été ignorées.");
  };

  const closeTab = (key: string) => {
    setTabs((t) => {
      const idx = t.findIndex((x) => x.key === key);
      const next = t.filter((x) => x.key !== key);
      const tiled = layout.remove(tiling, key, next.map((x) => x.key));
      setTiling(tiled);
      if (activeTab === key) setActiveTab((tiled.mode !== "tabs" && layout.focused(tiled)) || next[Math.max(0, idx - 1)]?.key || "dashboard");
      return next;
    });
  };

  // Vue côte à côte : disposition choisie dans le ruban, onglet actif suivi.
  const changeLayout = (mode: layout.LayoutMode) => {
    const open = tabs.map((t) => t.key);
    const active = open.includes(activeTab) ? activeTab : null;
    const next = layout.setMode(tiling, mode, open, active ?? open[0] ?? null);
    setTiling(next);
    if (mode !== "tabs" && layout.focused(next)) setActiveTab(layout.focused(next)!);
  };
  const focusPane = (pane: number) => {
    const key = tiling.panes[pane];
    setTiling({ ...tiling, focus: pane });
    if (key) setActiveTab(key);
  };
  const assignPane = (pane: number, key: string | null) => {
    const next = layout.assign(tiling, pane, key);
    setTiling(next);
    setActiveTab(layout.focused(next) ?? "dashboard");
  };
  useEffect(() => {
    if (activeTab !== "dashboard") setTiling((t) => layout.show(t, activeTab));
  }, [activeTab]);

  // « Ouvrir dans une nouvelle fenêtre » : la fenêtre /session reprend l'onglet
  // (lu chez l'ouvreur, jamais stocké) et se reconnecte ; l'onglet d'origine est fermé.
  const popOut = (key: string) => {
    const tab = tabs.find((t) => t.key === key && !t.tool);
    if (!tab) return;
    const nonce = crypto.randomUUID();
    const store = ((window as unknown as { __relayPopouts?: Record<string, SessionTab> }).__relayPopouts ??= {});
    store[nonce] = tab;
    const w = window.open(`/session#${nonce}`, `relay-${nonce}`, "popup,width=1280,height=800");
    if (!w) {
      delete store[nonce];
      toast("Fenêtre bloquée par le navigateur : autorisez les fenêtres surgissantes pour Relay.");
      return;
    }
    closeTab(key);
    toast(`${tab.name} : session ouverte dans une nouvelle fenêtre`);
  };
  useEffect(() => {
    const onMessage = (ev: MessageEvent) => {
      if (ev.origin !== location.origin || ev.data?.type !== "relay-reattach" || !ev.data.tab) return;
      const tab = { ...(ev.data.tab as SessionTab), key: `${ev.data.tab.key}-r${Date.now()}` };
      setTabs((t) => [...t, tab]);
      setActiveTab(tab.key);
    };
    window.addEventListener("message", onMessage);
    return () => window.removeEventListener("message", onMessage);
  }, []);

  const newEntry = (kind: Kind, folderId: string | null) =>
    setDialog({
      type: "entry",
      initial: {
        folderId,
        name: "",
        kind,
        host: "",
        port: 0,
        url: "",
        username: "",
        credentialId: null,
        settings: {},
        notes: "",
        favorite: false,
      },
    });

  const edit = (e: Entry, section?: "notes") => setDialog({ type: "entry", initial: entryInput(e), id: e.id, section });

  const saveEntry = async (input: EntryInput, id?: string) => {
    const saved = await api.saveEntry(input, id);
    await reload();
    setDialog(null);
    reveal(saved.folderId);
    select({ type: "entry", id: saved.id });
    toast(id ? "Entrée enregistrée" : "Entrée créée");
  };

  const duplicate = async (e: Entry) => {
    try {
      const saved = await api.saveEntry({ ...entryInput(e), name: `${e.name} (copie)`, favorite: false });
      await reload();
      select({ type: "entry", id: saved.id });
      toast("Entrée dupliquée");
    } catch (err) {
      toast((err as Error).message);
    }
  };

  const toggleFavorite = async (e: Entry) => {
    try {
      await api.saveEntry({ ...entryInput(e), favorite: !e.favorite }, e.id);
      await reload();
    } catch (err) {
      toast((err as Error).message);
    }
  };

  const askDelete = (s: Selection) => {
    if (s.type === "entry" && picked.length > 1 && picked.some((e) => e.id === s.id)) {
      const group = picked;
      setDialog({
        type: "confirm",
        title: "Supprimer les entrées",
        message: (
          <>
            Mettre en corbeille les <b>{group.length} entrées</b> sélectionnées ? Elles pourront être restaurées.
          </>
        ),
        label: "Supprimer",
        action: async () => {
          let done = 0;
          try {
            for (const e of group) {
              await api.deleteEntry(e.id);
              done++;
            }
          } catch (err) {
            toast((err as Error).message);
          }
          await reload();
          select({ type: "root" });
          if (done) toast(`${done} entrée(s) mise(s) en corbeille`);
        },
      });
    } else if (s.type === "entry") {
      const e = tree.entries.find((x) => x.id === s.id);
      if (!e) return;
      setDialog({
        type: "confirm",
        title: "Supprimer l'entrée",
        message: (
          <>
            Mettre en corbeille l'entrée <b>{e.name}</b> ? Elle pourra être restaurée.
          </>
        ),
        label: "Supprimer",
        action: async () => {
          try {
            await api.deleteEntry(e.id);
            await reload();
            select({ type: "root" });
            toast("Entrée mise en corbeille");
          } catch (err) {
            toast((err as Error).message);
          }
        },
      });
    } else if (s.type === "folder") {
      const f = tree.folders.find((x) => x.id === s.id);
      if (!f) return;
      const content = folderContent(tree, f.id);
      setDialog({
        type: "confirm",
        title: "Supprimer le dossier",
        message: (
          <>
            Mettre en corbeille le dossier <b>{f.name}</b>
            {content.entries + content.folders > 0 ? (
              <>
                {" "}et tout son contenu : <b>{content.entries} entrée(s)</b> et <b>{content.folders} sous-dossier(s)</b>
              </>
            ) : " (vide)"}
            {" "}? Il pourra être restauré d'un bloc.
          </>
        ),
        label: "Supprimer",
        action: async () => {
          try {
            await api.deleteFolder(f.id);
            await reload();
            select({ type: "root" });
            toast("Dossier mis en corbeille");
          } catch (err) {
            toast((err as Error).message);
          }
        },
      });
    }
  };

  const move = async (items: Drag[], folderId: string | null) => {
    try {
      for (const item of items) {
        if (item.type === "entry") {
          const e = tree.entries.find((x) => x.id === item.id);
          if (!e || (e.folderId ?? null) === folderId) continue;
          await api.saveEntry({ ...entryInput(e), folderId }, e.id);
        } else {
          const f = tree.folders.find((x) => x.id === item.id);
          if (!f || (f.parentId ?? null) === folderId) continue;
          await api.saveFolder({ name: f.name, parentId: folderId }, f.id);
        }
      }
      await reload();
      if (folderId) reveal(folderId);
    } catch (err) {
      toast((err as Error).message);
    }
  };

  const showHistory = (s: Selection) => {
    const item = s.type === "entry" ? tree.entries.find((x) => x.id === s.id) : s.type === "folder" ? tree.folders.find((x) => x.id === s.id) : undefined;
    if (item && s.type !== "root") setDialog({ type: "history", target: s.type, id: s.id, name: item.name });
  };

  const renameFolder = (id: string) => {
    const f = tree.folders.find((x) => x.id === id);
    if (f) setDialog({ type: "folder", parentId: f.parentId, id: f.id, name: f.name });
  };

  const ribbon: RibbonTab[] = useMemo(
    () => [
      {
        id: "home",
        label: "Accueil",
        groups: [
          {
            label: "Session",
            actions: [
              {
                id: "open",
                label: picked.length > 1 ? `Ouvrir (${picked.length})` : selectedEntry?.kind === "web" ? "Ouvrir le site" : "Ouvrir la session",
                Icon: selectedEntry?.kind === "web" ? ExternalLink : Play,
                color: "#3fb950",
                large: true,
                disabled: !picked.length,
                onClick: () => picked.forEach((e) => open(e)),
              },
              {
                id: "record", label: "Ouvrir et enregistrer", Icon: CircleDot, color: "#f85149",
                disabled: !selectedEntry || !canRecord(selectedEntry),
                onClick: () => selectedEntry && open(selectedEntry, true),
              },
              { id: "test-connection", label: "Tester la connexion", Icon: Activity, color: "#58a6ff",
                disabled: !selectedEntry || !canTestConnection(selectedEntry),
                onClick: () => selectedEntry && setDialog({ type: "connection-test", entry: selectedEntry }) },
              { id: "quick", label: "Connexion rapide", Icon: PlugZap, color: "#e3b341", onClick: () => setDialog({ type: "quick" }) },
              { id: "workspaces", label: "Espaces de travail", Icon: FolderOpen, onClick: () => setDialog({type:"workspaces"}) },
            ],
          },
          {
            label: "Ajouter",
            actions: [
              { id: "new", label: "Nouvelle entrée", Icon: Plus, color: "#58a6ff", large: true, onClick: () => setDialog({ type: "kind", folderId: selectedFolderId }) },
              { id: "folder", label: "Nouveau dossier", Icon: FolderPlus, color: FOLDER_COLOR, onClick: () => setDialog({ type: "folder", parentId: selectedFolderId }) },
              ...(Object.keys(KINDS) as Kind[]).slice(0, 2).map((k) => ({
                id: "new-" + k,
                label: `Entrée ${KINDS[k].label}`,
                Icon: KINDS[k].Icon,
                color: KINDS[k].color,
                onClick: () => newEntry(k, selectedFolderId),
              })),
            ],
          },
          {
            label: "Édition",
            actions: [
              {
                id: "edit",
                label: "Modifier",
                Icon: Pencil,
                large: true,
                disabled: selection.type === "root",
                onClick: () => {
                  if (selectedEntry) edit(selectedEntry);
                  else if (selection.type === "folder") renameFolder(selection.id);
                },
              },
              { id: "dup", label: "Dupliquer", Icon: Copy, disabled: !selectedEntry, onClick: () => selectedEntry && duplicate(selectedEntry) },
              { id: "del", label: "Supprimer", Icon: Trash2, color: "#f85149", disabled: selection.type === "root", onClick: () => askDelete(selection) },
              {
                id: "fav",
                label: selectedEntry?.favorite ? "Retirer des favoris" : "Ajouter aux favoris",
                Icon: Star,
                color: "#e3b341",
                disabled: !selectedEntry,
                onClick: () => selectedEntry && toggleFavorite(selectedEntry),
              },
            ],
          },
          {
            label: "Commandes",
            actions: [
              {
                id: "cmd",
                label: "Commande SSH",
                Icon: Zap,
                color: "#e3b341",
                large: true,
                onClick: () => openCommand(selection.type === "root" ? [] : sshTargets(selection)),
              },
              { id: "snippets", label: "Extraits", Icon: SquareTerminal, color: "#3fb950", active: snippets, onClick: () => setSnippets((v) => !v) },
            ],
          },
          {
            label: "Coffre",
            actions: [{ id: "creds", label: "Identifiants", Icon: KeyRound, color: "#d29922", large: true, onClick: () => setDialog({ type: "credentials" }) },
              { id: "passgen", label: "Générateur", Icon: Dices, color: "#d29922", onClick: () => setDialog({ type: "passgen" }) }],
          },
          {
            label: "Importer",
            actions: [{ id: "import", label: "Importer / Exporter", Icon: FileUp, color: "#58a6ff", large: true, onClick: () => setDialog({ type: "import" }) }],
          },
          {
            label: "Données",
            actions: [
              { id: "availability", label: "Disponibilité", Icon: Activity, color: "#3fb950", large: true, onClick: () => openAvailability(selectedFolderId) },
              { id: "reload", label: "Actualiser", Icon: RefreshCw, onClick: () => reload().then(() => toast("Données actualisées")) },
              { id: "history", label: "Historique", Icon: History, color: "#58a6ff", disabled: selection.type === "root", onClick: () => showHistory(selection) },
              { id: "nettools", label: "Outils réseau", Icon: Network, color: "#58a6ff", disabled: !selectedEntry || selectedEntry.kind === "pve", onClick: () => selectedEntry && setDialog({ type: "nettools", entry: selectedEntry }) },
              { id: "wake", label: "Réveiller", Icon: Power, color: "#3fb950", disabled: !picked.some(macOf), onClick: () => wake(picked.filter(macOf)) },
            ],
          },
        ],
      },
      {
        id: "view",
        label: "Affichage",
        groups: [
          {
            label: "Thème",
            actions: [
              { id: "dark", label: "Sombre", Icon: Moon, large: true, active: theme === "dark", onClick: () => setTheme("dark") },
              { id: "light", label: "Clair", Icon: Sun, large: true, active: theme === "light", onClick: () => setTheme("light") },
            ],
          },
          {
            label: "Navigation",
            actions: [
              { id: "expand", label: "Tout développer", Icon: ChevronsUpDown, onClick: () => setExpanded(new Set(tree.folders.map((f) => f.id))) },
              { id: "collapse", label: "Tout réduire", Icon: ChevronsDownUp, onClick: () => setExpanded(new Set()) },
              { id: "dash", label: "Tableau de bord", Icon: LayoutDashboard, onClick: () => setActiveTab("dashboard") },
            ],
          },
          {
            label: "Disposition",
            actions: [
              { id: "layout-tabs", label: "Onglets", Icon: Square, onClick: () => changeLayout("tabs") },
              { id: "layout-columns", label: "Côte à côte", Icon: Columns2, onClick: () => changeLayout("columns") },
              { id: "layout-rows", label: "Haut / bas", Icon: Rows2, onClick: () => changeLayout("rows") },
              { id: "layout-grid", label: "Mosaïque 4", Icon: LayoutGrid, onClick: () => changeLayout("grid") },
              { id: "popout", label: "Nouvelle fenêtre", Icon: AppWindow, disabled: !tabs.some((t) => t.key === activeTab && !t.tool), onClick: () => popOut(activeTab) },
            ],
          },
        ],
      },
      {
        id: "admin",
        label: "Administration",
        groups: [
          {
            label: "Suivi",
            actions: [
              { id: "audit", label: "Journal d'activité", Icon: History, color: "#58a6ff", large: true, onClick: () => setDialog({ type: "audit" }) },
              { id: "recordings", label: "Enregistrements", Icon: Film, color: "#58a6ff", large: true, onClick: () => setDialog({ type: "recordings" }) },
            ],
          },
          {
            label: "Mobile",
            actions: [{ id: "devices", label: "Appareils", Icon: Smartphone, color: "#3fb950", large: true, onClick: () => setDialog({ type: "devices" }) }],
          },
          {
            label: "Synchronisation",
            actions: [{ id: "sources", label: "Sources de synchro", Icon: RefreshCw, color: "#e57000", large: true, onClick: () => setDialog({ type: "sources" }) }],
          },
          {
            label: "Maintenance",
            actions: [
              { id: "trash", label: "Corbeille", Icon: Trash2, color: "#f85149", large: true, onClick: () => setDialog({ type: "trash" }) },
              { id: "dups", label: "Doublons", Icon: CopyX, color: "#d29922", large: true, onClick: () => setDialog({ type: "duplicates" }) },
              ...(me?.localAuth&&me.isAdmin?[{id:"users",label:"Comptes locaux",Icon:Users,large:true,onClick:()=>setDialog({type:"users" as const})}]:[]),
              ...(me?.canManageBackups ? [{ id: "backups", label: "Sauvegarde", Icon: HardDrive, color: "#58a6ff", large: true, onClick: () => setDialog({type:"backups" as const}) }] : []),
            ],
          },
          {
            label: "Aide",
            actions: [{ id: "about", label: "À propos", Icon: Info, large: true, onClick: () => setDialog({ type: "about" }) }],
          },
        ],
      },
    ],
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [selection, selectedEntry, selectedFolderId, theme, tree, me, multi, tabs, activeTab, tiling, snippets],
  );

  if (fatal) {
    return (
      <div className="fatal">
        <h1>Relay</h1>
        <p>{fatal}</p>
        <button className="btn primary" onClick={() => location.reload()}>
          Recharger
        </button>
      </div>
    );
  }

  // Raccourcis clavier (arborescence et onglets), jamais pris à une session
  // ouverte : le terminal / le bureau distant garde Ctrl+W, Ctrl+F, F5…
  // (Ctrl+W et Ctrl+Tab peuvent être réservés par le navigateur.)
  const keyRef = useRef<(ev: KeyboardEvent) => void>(() => {});
  keyRef.current = (ev) => {
    const t = ev.target as HTMLElement;
    const inBody = t === document.body || !!t.closest(".nav");
    const inDashboard = !!t.closest(".doc-body") && activeTab === "dashboard";
    if (dialog || menu || (!inBody && !inDashboard && !t.closest(".doc-tabs"))) return;
    const ctrl = ev.ctrlKey || ev.metaKey;
    const key = ev.key.length === 1 ? ev.key.toLowerCase() : ev.key;
    const plain = !ctrl && !ev.altKey && !t.matches("input, textarea, select, button, a, [contenteditable]");
    let done = true;
    if (ctrl && !ev.altKey && key === "f") {
      searchRef.current?.focus();
      searchRef.current?.select();
    } else if (key === "F5" && !ctrl) {
      reload().then(
        () => toast("Arborescence actualisée"),
        (err: Error) => toast(err.message),
      );
    } else if (ctrl && key === "w" && activeTab !== "dashboard") {
      closeTab(activeTab);
    } else if (ctrl && key === "Tab") {
      const keys = ["dashboard", ...tabs.map((x) => x.key)];
      const i = keys.indexOf(activeTab);
      setActiveTab(keys[(i + (ev.shiftKey ? -1 : 1) + keys.length) % keys.length]);
    } else if (plain && inBody && key === "Enter" && picked.length) {
      picked.forEach((e) => open(e));
    } else if (plain && inBody && key === "Enter" && selection.type === "folder") {
      toggle(selection.id);
    } else if (plain && inBody && key === "Delete" && selection.type !== "root") {
      askDelete(selection);
    } else if (plain && inBody && key === "F2" && selection.type !== "root") {
      if (selectedEntry) edit(selectedEntry);
      else if (selection.type === "folder") renameFolder(selection.id);
    } else done = false;
    if (done) ev.preventDefault();
  };
  useEffect(() => {
    const h = (ev: KeyboardEvent) => keyRef.current(ev);
    window.addEventListener("keydown", h);
    return () => window.removeEventListener("keydown", h);
  }, []);

  const menuItems = (s: Selection) => {
    const e = s.type === "entry" ? tree.entries.find((x) => x.id === s.id) : undefined;
    const folderId = s.type === "folder" ? s.id : s.type === "entry" ? (e?.folderId ?? null) : null;
    const items: ({ label: string; Icon: typeof Play; run: () => void; danger?: boolean } | "sep")[] = [];
    if (e && picked.length > 1 && picked.includes(e)) {
      const group = picked;
      items.push({ label: `Ouvrir les ${group.length} entrées`, Icon: Play, run: () => group.forEach((x) => open(x)) });
      if (group.some(macOf)) items.push({ label: "Réveiller (Wake-on-LAN)", Icon: Power, run: () => wake(group.filter(macOf)) });
      items.push("sep");
      items.push({ label: `Supprimer les ${group.length} entrées`, Icon: Trash2, run: () => askDelete(s), danger: true });
      return items;
    }
    if (e) {
      items.push({ label: e.kind === "web" ? "Ouvrir le site" : "Ouvrir la session", Icon: e.kind === "web" ? ExternalLink : Play, run: () => open(e) });
      if (canTestConnection(e)) items.push({ label: "Tester la connexion", Icon: Activity, run: () => setDialog({ type: "connection-test", entry: e }) });
      if (e.kind !== "pve") items.push({ label: "Outils réseau…", Icon: Network, run: () => setDialog({ type: "nettools", entry: e }) });
      if (macOf(e)) items.push({ label: "Réveiller (Wake-on-LAN)", Icon: Power, run: () => wake([e]) });
      if (macOf(e) && canTestConnection(e)) items.push({ label: "Réveiller puis ouvrir la session", Icon: Power, run: () => wakeThenOpen({ entry: e, record: false }) });
      if (canRecord(e)) items.push({ label: "Ouvrir et enregistrer", Icon: CircleDot, run: () => open(e, true) });
      items.push({ label: "Modifier…", Icon: Pencil, run: () => edit(e) });
      items.push({ label: "Dupliquer", Icon: Copy, run: () => duplicate(e) });
      items.push({ label: e.favorite ? "Retirer des favoris" : "Ajouter aux favoris", Icon: Star, run: () => toggleFavorite(e) });
      items.push("sep");
    }
    if(s.type==="folder") items.push({label:"Identifiants du dossier",Icon:KeyRound,run:()=>setDialog({type:"folder-credentials",id:s.id})});
    if (s.type === "folder" || s.type === "root") {
      items.push({ label: "Voir la disponibilité", Icon: Activity, run: () => openAvailability(s.type === "folder" ? s.id : null) });
      items.push("sep");
    }
    const targets = sshTargets(s);
    if (targets.length) {
      items.push({ label: targets.length > 1 ? `Exécuter une commande (${targets.length} serveurs SSH)…` : "Exécuter une commande…", Icon: Zap, run: () => openCommand(targets) });
      items.push("sep");
    }
    items.push({ label: "Nouvelle entrée…", Icon: Plus, run: () => setDialog({ type: "kind", folderId }) });
    items.push({ label: "Nouveau dossier…", Icon: FolderPlus, run: () => setDialog({ type: "folder", parentId: folderId }) });
    if (s.type === "folder") items.push({ label: "Renommer…", Icon: Pencil, run: () => renameFolder(s.id) });
    if (s.type !== "root") {
      items.push("sep");
      items.push({ label: "Historique des versions…", Icon: History, run: () => showHistory(s) });
      items.push({ label: "Supprimer", Icon: Trash2, run: () => askDelete(s), danger: true });
    }
    return items;
  };

  const activeSession = tabs.find((t) => t.key === activeTab);
  // Variables des extraits : onglet, sinon entrée choisie dans l'arborescence.
  const snippetVars = (key: string): Vars => {
    const tab = tabs.find((t) => t.key === key);
    const entry = tab ? tree.entries.find((e) => e.id === tab.entryId) : selectedEntry;
    const target = tab?.quick?.target ?? entry;
    const credId = tab?.quick ? tab.quick.target.credentialId : entry && effectiveCredential(tree, entry).id;
    return {
      host: target?.host ?? "",
      port: target?.port || (target?.kind === "ssh" ? 22 : 0),
      user: tab?.prompted?.username || credentials.find((c) => c.id === credId)?.username || target?.username || "",
      name: entry?.name ?? tab?.name ?? "",
    };
  };
  const tiledView = tiling.mode !== "tabs" && activeTab !== "dashboard";
  const paneHead = (pane: number, tab: SessionTab | null) => (
    <div className="pane-head">
      <select aria-label={`Session du panneau ${pane + 1}`} value={tab?.key ?? ""} onChange={(e) => assignPane(pane, e.target.value || null)}>
        <option value="">(panneau vide)</option>
        {tabs.map((x) => <option key={x.key} value={x.key}>{x.name}</option>)}
      </select>
      {tab && !tab.tool && (
        <button className="tab-close" title="Ouvrir dans une nouvelle fenêtre" aria-label="Ouvrir dans une nouvelle fenêtre" onClick={() => popOut(tab.key)}>
          <AppWindow size={14} />
        </button>
      )}
    </div>
  );

  return (
    <div className="app">
      <header className="titlebar">
        <img src="/favicon.svg" alt="" className="logo" />
        <span className="app-name">Relay</span>
        <span className="title-sep">—</span>
        <span className="title-vault">{VAULT_NAME}</span>
        <span className="title-context">
          {activeSession ? activeSession.name : selectedEntry ? selectedEntry.name : ""}
        </span>
        <div className="spacer" />
        <InstallPWA />
        <span className="title-user">{me?.user}</span>
 {me?.localAuth&&<><button className="icon-btn" title="Changer mon mot de passe" onClick={()=>setDialog({type:"password"})}><KeyRound size={15}/></button><button className="icon-btn" title="Se déconnecter" onClick={()=>{void localAuthApi.logout().then(()=>location.reload()).catch((e:Error)=>toast(e.message))}}><LogOut size={15}/></button></>}
      </header>

      <Ribbon tabs={ribbon} />

      <div className="workspace">
        <aside className="nav">
          <div className="nav-header">
            <span>Navigation</span>
          </div>
          <div className="nav-vault">
            <KeyRound size={14} color="#58a6ff" />
            <span>Coffre : {VAULT_NAME}</span>
          </div>
          <div className="nav-search">
            <Search size={14} />
            <input ref={searchRef} placeholder="Rechercher (nom, hôte, notes, étiquettes, champs)… (Ctrl+F)" value={search} onChange={(e) => setSearch(e.target.value)} />
            {(search || filters.tag || filters.kind) && (
              <button className="icon-btn" onClick={() => { setSearch(""); setFilters({ tag: "", kind: "" }); }} title="Effacer">
                <X size={13} />
              </button>
            )}
          </div>
          <div className="nav-filters">
            <select aria-label="Filtrer par étiquette" value={filters.tag} onChange={(e) => setFilters({ ...filters, tag: e.target.value })}>
              <option value="">Toutes les étiquettes</option>
              {allTags(tree.entries).map((t) => <option key={t} value={t}>{t}</option>)}
            </select>
            <select aria-label="Filtrer par protocole" value={filters.kind} onChange={(e) => setFilters({ ...filters, kind: e.target.value as Kind | "" })}>
              <option value="">Tous les protocoles</option>
              {(Object.keys(KINDS) as Kind[]).map((k) => <option key={k} value={k}>{KINDS[k].label}</option>)}
            </select>
          </div>
          <NavTree
            tree={tree}
            connectionStatus={connectionStatus}
            vaultName={VAULT_NAME}
            selection={selection}
            expanded={expanded}
            search={search}
            filters={filters}
            mode={navMode}
            recent={recent}
            onSelect={(s) => {
              select(s);
              if (s.type === "entry" && (search || filters.tag || filters.kind || navMode !== "nav")) {
                const e = tree.entries.find((x) => x.id === s.id);
                if (e) reveal(e.folderId);
              }
            }}
            onToggle={toggle}
            onOpen={open}
            onContextMenu={(sel, x, y) => setMenu({ sel, x, y })}
            onMove={move}
            multi={multi}
            onMulti={setMulti}
          />
          <div className="nav-tabs">
            {(
              [
                ["nav", "Navigation"],
                ["fav", "Favoris"],
                ["recent", "Récents"],
              ] as const
            ).map(([id, label]) => (
              <button key={id} className={navMode === id ? "active" : ""} onClick={() => setNavMode(id)}>
                {label}
              </button>
            ))}
          </div>
        </aside>

        <main className="content">
          <div className="doc-tabs">
            <button className={`doc-tab ${activeTab === "dashboard" ? "active" : ""}`} onClick={() => setActiveTab("dashboard")}>
              <LayoutDashboard size={14} /> Tableau de bord
            </button>
            {tabs.map((t) => (
              <div
                key={t.key}
                className={`doc-tab ${activeTab === t.key ? "active" : ""}`}
                onClick={() => setActiveTab(t.key)}
                onAuxClick={(e) => e.button === 1 && closeTab(t.key)}
                title={t.name}
              >
                {t.tool === "command" ? <Zap size={14} color="#e3b341" /> : t.tool === "availability" ? <Activity size={14} color="#3fb950" /> : <KindIcon kind={t.kind} size={14} />}
                <span>{t.name}</span>
                {!t.tool && (
                  <button className="tab-close" title="Ouvrir dans une nouvelle fenêtre" aria-label={`Ouvrir ${t.name} dans une nouvelle fenêtre`}
                    onClick={(e) => { e.stopPropagation(); popOut(t.key); }}>
                    <AppWindow size={12} />
                  </button>
                )}
                <button
                  className="tab-close"
                  onClick={(e) => {
                    e.stopPropagation();
                    closeTab(t.key);
                  }}
                  title="Fermer la session"
                >
                  <X size={12} />
                </button>
              </div>
            ))}
          </div>
          <div className={`doc-body${tiledView ? ` tiled tiled-${tiling.mode}` : ""}`}>
            <div style={{ display: activeTab === "dashboard" ? "block" : "none", height: "100%", overflow: "auto" }}>
              <Dashboard
                tree={tree}
                connectionStatus={connectionStatus}
                credentials={credentials}
                selection={selection}
                vaultName={VAULT_NAME}
                onOpen={open}
                onEdit={edit}
                onFolderCredentials={(id)=>setDialog({type:"folder-credentials",id})}
                onTest={(entry) => setDialog({ type: "connection-test", entry })}
                onToggleFavorite={toggleFavorite}
                onSelect={(s) => {
                  select(s);
                  if (s.type === "folder") reveal(s.id);
                }}
                onNewEntry={() => setDialog({ type: "kind", folderId: selectedFolderId })}
                onToast={toast}
              />
            </div>
            {tabs.map((t) => {
              const pane = tiledView ? tiling.panes.indexOf(t.key) : -1;
              const shown = tiledView ? pane >= 0 : activeTab === t.key;
              const cell = pane >= 0 ? layout.paneCell(tiling.mode, pane) : null;
              return (
              <div key={t.key} className={pane >= 0 ? `pane${pane === tiling.focus ? " focused" : ""}` : "pane-slot"} data-pane={pane >= 0 ? pane + 1 : undefined}
                style={cell ? { gridRow: cell.row, gridColumn: cell.column } : undefined}
                onMouseDownCapture={pane >= 0 && pane !== tiling.focus ? () => focusPane(pane) : undefined}>
              {pane >= 0 && paneHead(pane, t)}
              <div className="pane-body">
              {t.tool === "availability" ? (
                <AvailabilityView key={t.key} tab={t} active={shown} tree={tree} results={connectionStatus}
                  onResult={updateConnectionStatus} onOpen={open} onTest={(entry) => setDialog({ type: "connection-test", entry })} />
              ) : t.tool === "command" ? (
                <CommandView key={t.key} tab={t} active={shown} tree={tree} onToast={toast} />
              ) : t.kind === "pve" ? (
                <PveSessionView key={t.key} tab={t} active={shown} onToast={toast} />
              ) : (
                <SessionView key={t.key} tab={t} active={shown} onToast={toast}
                  onReconnect={t.quick ? () => setDialog({ type: "quick", initial: t.quick?.target, replaceKey: t.key }) : undefined} />
              )}
              </div>
              </div>
              );
            })}
            {tiledView && tiling.panes.map((k, i) => k === null && (
              <div key={`empty-${i}`} className={`pane empty${i === tiling.focus ? " focused" : ""}`} data-pane={i + 1}
                style={{ gridRow: layout.paneCell(tiling.mode, i).row, gridColumn: layout.paneCell(tiling.mode, i).column }}
                onMouseDownCapture={() => i !== tiling.focus && setTiling({ ...tiling, focus: i })}>
                {paneHead(i, null)}
                <div className="pane-body">Panneau vide : choisissez une session dans son en-tête.</div>
              </div>
            ))}
          </div>
        </main>
        <Snippets open={snippets} active={activeTab} varsOf={snippetVars} onToast={toast} onClose={() => setSnippets(false)} />
      </div>

      <footer className="statusbar">
        <span>{me ? `Connecté : ${me.user}` : "Connexion…"}</span>
        <span className="sb-sep" />
        <span>
          {tree.entries.length} entrée(s) · {tree.folders.length} dossier(s) · {credentials.length} identifiant(s)
        </span>
        <span className="sb-sep" />
        <span>{tabs.filter((t) => !t.tool).length} session(s) ouverte(s)</span>
        <div className="spacer" />
        {selection.type !== "root" && <span className="muted">{pathOf(tree, selectedFolderId) || VAULT_NAME}</span>}
        <span className="sb-sep" />
        <span>Relay {me?.version}</span>
      </footer>

      {menu && (
        <div className="ctx-menu" style={{ left: menu.x, top: menu.y }} onClick={(e) => e.stopPropagation()}>
          {menuItems(menu.sel).map((it, i) =>
            it === "sep" ? (
              <div key={i} className="ctx-sep" />
            ) : (
              <button
                key={i}
                className={it.danger ? "danger" : ""}
                onClick={() => {
                  setMenu(null);
                  it.run();
                }}
              >
                <it.Icon size={14} /> {it.label}
              </button>
            ),
          )}
        </div>
      )}

      {dialog?.type==="users"&&me&&<UsersDialog current={me.user} onClose={()=>setDialog(null)}/>}
 {dialog?.type==="password"&&<PasswordDialog onClose={()=>setDialog(null)}/>}
 {dialog?.type==="backups"&&<BackupDialog onClose={()=>setDialog(null)}/>}
      {dialog?.type==="workspaces"&&<WorkspacesDialog tree={tree} currentIds={tabs.filter(t=>!t.tool&&!t.quick).map(t=>t.entryId)} onOpen={openWorkspace} onClose={()=>setDialog(null)}/>}
      {dialog?.type==="folder-credentials"&&tree.folders.find(f=>f.id===dialog.id)&&<FolderCredentialsDialog folder={tree.folders.find(f=>f.id===dialog.id)!} tree={tree} credentials={credentials} onSaved={reload} onClose={()=>setDialog(null)}/>}
      {dialog?.type === "connection-test" && (
        <ConnectionTestDialog key={dialog.entry.id} entry={dialog.entry} onClose={() => setDialog(null)} onResult={updateConnectionStatus}
          onOpen={() => { open(dialog.entry); setDialog(null); }} />
      )}
      {dialog?.type === "quick" && (
        <QuickConnectDialog credentials={credentials} initial={dialog.initial} onClose={() => setDialog(null)}
          onConnect={(target, token) => openQuick(target, token, dialog.replaceKey)} />
      )}
      {dialog?.type === "kind" && (
        <KindPicker
          onClose={() => setDialog(null)}
          onPick={(k) => newEntry(k, dialog.folderId)}
        />
      )}
      {dialog?.type === "entry" && (
        <EntryDialog
          key={dialog.id ?? "new"}
          initial={dialog.initial}
          isNew={!dialog.id}
          initialSection={dialog.section}
          tree={tree}
          credentials={credentials}
          vaultName={VAULT_NAME}
          onSave={(e) => saveEntry(e, dialog.id)}
          onClose={() => setDialog(null)}
          onManageCredentials={() => setDialog({ type: "credentials" })}
        />
      )}
      {dialog?.type === "folder" && (
        <FolderDialog
          title={dialog.id ? "Propriétés du dossier" : "Nouveau dossier"}
          initial={tree.folders.find((f) => f.id === dialog.id)}
          onClose={() => setDialog(null)}
          onSubmit={async (name, settings) => {
            try {
              const f = await api.saveFolder({ name, parentId: dialog.parentId, settings }, dialog.id);
              await reload();
              setDialog(null);
              if (dialog.parentId) reveal(dialog.parentId);
              select({ type: "folder", id: f.id });
            } catch (err) {
              toast((err as Error).message);
            }
          }}
        />
      )}
      {dialog?.type === "prompt" && (
        <CredentialPrompt
          name={dialog.entry.name}
          kind={dialog.entry.kind}
          initial={promptDefaults(tree, credentials, dialog.entry)}
          onClose={() => setDialog(null)}
          onSubmit={(c, remember) => {
            if (remember) rememberCredentials(dialog.entry.id, c);
            setDialog(null);
            open(dialog.entry, dialog.record, c);
          }}
        />
      )}
      {dialog?.type === "credentials" && (
        <CredentialsDialog
          credentials={credentials}
          onChanged={reload}
          onClose={() => setDialog(null)}
          onToast={toast}
        />
      )}
      {dialog?.type === "nettools" && <NetToolsDialog entry={dialog.entry} onClose={() => setDialog(null)} onToast={toast} />}
      {dialog?.type === "wake" && (
        <WakeDialog items={dialog.items} onClose={() => setDialog(null)}
          onReady={(item) => {
            // Avant open() : la saisie d'identifiants peut prendre la place de cette fenêtre.
            setDialog((d) => {
              const rest = d?.type === "wake" ? d.items.filter((x) => x !== item) : [];
              return rest.length ? { type: "wake", items: rest } : d?.type === "wake" ? null : d;
            });
            open(item.entry, item.record, item.prompted, true);
          }} />
      )}
      {dialog?.type === "passgen" && <PasswordGenerator onClose={() => setDialog(null)} onToast={toast} />}
      {dialog?.type === "recordings" && <RecordingsDialog onClose={() => setDialog(null)} />}
      {dialog?.type === "devices" && <DevicesDialog onClose={() => setDialog(null)} onToast={toast} />}
      {dialog?.type === "audit" && <AuditDialog onClose={() => setDialog(null)} />}
      {dialog?.type === "duplicates" && (
        <ErrorBoundary label="La fenêtre des doublons a rencontré une erreur" onReset={() => setDialog(null)}>
          <DuplicatesDialog
            tree={tree}
            credentials={credentials}
            onChanged={reload}
            onSelect={(id) => {
              const e = tree.entries.find((x) => x.id === id);
              if (e) reveal(e.folderId);
              select({ type: "entry", id });
              setDialog(null);
            }}
            onClose={() => setDialog(null)}
            onToast={toast}
          />
        </ErrorBoundary>
      )}
      {dialog?.type === "trash" && <TrashDialog onChanged={reload} onClose={() => setDialog(null)} onToast={toast} />}
      {dialog?.type === "history" && (
        <HistoryDialog type={dialog.target} id={dialog.id} name={dialog.name} onRestored={reload} onClose={() => setDialog(null)} onToast={toast} />
      )}
      {dialog?.type === "sources" && (
        <SourcesDialog credentials={credentials} onSynced={reload} onClose={() => setDialog(null)} onToast={toast} />
      )}
      {dialog?.type === "import" && (
        <ErrorBoundary label="La fenêtre d'import a rencontré une erreur" onReset={() => setDialog(null)}>
          <ImportDialog
          admin={!!me?.admin}
          onBackup={() => setDialog({ type: "backups" })}
          onClose={() => setDialog(null)}
          onDone={async (rootId, msg) => {
            await reload();
            setDialog(null);
            if (rootId) select({ type: "folder", id: rootId });
            toast(msg);
          }}
          />
        </ErrorBoundary>
      )}
      {dialog?.type === "confirm" && (
        <Confirm title={dialog.title} message={dialog.message} danger confirmLabel={dialog.label} onConfirm={dialog.action} onClose={() => setDialog(null)} />
      )}
      {dialog?.type === "about" && (
        <Modal title="À propos de Relay" onClose={() => setDialog(null)} width={460} icon={<Info size={16} />}>
          <div className="about">
            <img src="/favicon.svg" alt="" width={56} />
            <div>
              <h2>Relay {me?.version}</h2>
              <p>Gestionnaire de connexions à distance pour le homelab : RDP, SSH, VNC et accès web, avec coffre d'identifiants chiffré.</p>
              <p className="muted small">Les sessions passent par guacd (Apache Guacamole, licence Apache 2.0).</p>
            </div>
          </div>
        </Modal>
      )}

      <div className="toasts">
        {toasts.map((t) => (
          <div key={t.id} className="toast">
            {t.msg}
          </div>
        ))}
      </div>
    </div>
  );
}
