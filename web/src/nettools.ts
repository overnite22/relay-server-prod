import { req } from "./api";
import type { ConnectionTest, Entry } from "./types";

export interface PortResult {
  port: number;
  status: ConnectionTest["status"];
  durationMs: number;
}

const path = (id: string, tool: string) => `/api/entries/${encodeURIComponent(id)}/${tool}`;

/** Outils lancés par le serveur, sur l'hôte d'une entrée existante uniquement. */
export const toolsApi = {
  dns: (id: string) => req<{ host: string; answers: { address: string; names: string[] }[] }>("POST", path(id, "tools/dns")),
  ports: (id: string, ports: number[]) => req<{ host: string; address: string; results: PortResult[] }>("POST", path(id, "tools/ports"), { ports }),
  wake: (id: string) => req<{ mac: string }>("POST", path(id, "wake")),
};

export const DEFAULT_PORTS = "22, 80, 443, 445, 3389, 5900, 5985, 8006";
const MAX_PORTS = 100;

/** « 22, 80 443; 8000-8010 » ; mêmes règles que Relay Desktop. */
export function parsePorts(text: string): number[] {
  const out = new Set<number>();
  const port = (t: string) => {
    const n = /^\d{1,5}$/.test(t) ? Number(t) : 0;
    if (n < 1 || n > 65535) throw new Error(`Port invalide : « ${t} » (1 à 65535).`);
    return n;
  };
  for (const item of text.split(/[\s,;]+/).filter(Boolean)) {
    const at = item.indexOf("-");
    const [a, b] = at < 0 ? [port(item), port(item)] : [port(item.slice(0, at)), port(item.slice(at + 1))];
    if (a > b) throw new Error(`Plage de ports inversée : « ${item} ».`);
    if (b - a >= MAX_PORTS) throw new Error(`${MAX_PORTS} ports au plus par test.`);
    for (let p = a; p <= b; p++) out.add(p);
    if (out.size > MAX_PORTS) throw new Error(`${MAX_PORTS} ports au plus par test.`);
  }
  if (!out.size) throw new Error("Indiquez au moins un port.");
  return [...out];
}

const SERVICES: Record<number, string> = {
  21: "FTP", 22: "SSH", 23: "Telnet", 25: "SMTP", 53: "DNS", 80: "HTTP", 88: "Kerberos", 110: "POP3", 135: "RPC Windows", 139: "NetBIOS",
  143: "IMAP", 389: "LDAP", 443: "HTTPS", 445: "SMB", 465: "SMTP (envoi)", 587: "SMTP (envoi)", 636: "LDAPS", 993: "IMAPS", 995: "POP3S",
  1433: "SQL Server", 1521: "Oracle", 3306: "MySQL / MariaDB", 3389: "RDP", 5432: "PostgreSQL", 5900: "VNC", 5985: "WinRM (HTTP)",
  5986: "WinRM (HTTPS)", 6379: "Redis", 8006: "Proxmox VE", 8080: "HTTP (autre)", 8443: "HTTPS (autre)",
};
export const service = (port: number) => SERVICES[port] ?? "";

export const macOf = (e: Pick<Entry, "settings">) => (typeof e.settings.mac === "string" ? e.settings.mac : "");
/** Réveil demandé avant l'ouverture (sessions seulement : un site s'ouvre dans le navigateur). */
export const wakesFirst = (e: Entry) => !!macOf(e) && e.settings.wakeBeforeOpen === true && ["ssh", "rdp", "vnc"].includes(e.kind);
