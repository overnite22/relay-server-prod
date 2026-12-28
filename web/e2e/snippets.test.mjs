// Tests unitaires des extraits (mêmes cas que core/src/snippets.rs de Relay Desktop) :
// node --experimental-strip-types web/e2e/snippets.test.mjs
import assert from "node:assert/strict";
import * as sn from "../src/snippets.ts";

const vars = { host: "203.0.113.7", port: 2222, user: "admin", name: "srv-lab-web" };
const at = { date: "2026-12-25", time: "14:05:09" };
const put = (t, a = {}) => sn.expand(t, vars, at, a);

assert.equal(put("ssh {user}@{host} -p {port} # {name} {date} {time}"), "ssh admin@203.0.113.7 -p 2222 # srv-lab-web 2026-12-25 14:05:09");
for (const same of ["echo ${user} %{host} #{name}", "docker ps --format '{{name}} {{.Names}}'", "awk '{print $1}' f", "{Host} {inconnu} {} {?} {? } {host", "f() {\nhost}", "é{ü}{"]) {
  assert.equal(put(same), same);
  assert.equal(sn.hasVariables(same), false);
}
assert.equal(put("{ {host} }{user}é"), "{ 203.0.113.7 }adminé");

const text = "systemctl {?Action} {? Service } && systemctl status {?Service}";
assert.deepEqual(sn.questions(text), ["Action", "Service"]);
assert.equal(put(text, { Action: "restart", Service: "nginx" }), "systemctl restart nginx && systemctl status nginx");
assert.equal(put("echo {?A}.", { A: "x\ry\n\x1b[31m{host}" }), "echo xy[31m{host}.");
assert.ok(["Mot de passe root", "Code PIN", "API token"].every(sn.masked) && !["Service", "Opinion"].some(sn.masked));

const snip = (name, command, more = {}) => ({ id: name, name, command, description: "", category: "", enter: false, shortcut: "", sudo: false, ...more });
assert.equal(put("echo {password} {MDP}"), "echo {password} {MDP}");
assert.throws(() => sn.checked(snip("x", "echo {password}"), []), /jamais/);
assert.doesNotThrow(() => sn.checked(snip("x", "echo ${password}"), []));

assert.deepEqual(sn.keysyms("aé€\n", false), [0x61, 0xe9, 0x010020ac]);
assert.deepEqual(sn.keysyms("a\r\n\tb\x1b\n\n", true), [0x61, 0xff0d, 0xff09, 0x62, 0xff0d]);
assert.ok(sn.multiline("a\nb") && !sn.multiline("a\n"));

assert.equal(sn.shortcutKey(sn.parseShortcut(" maj + CTRL+k")), "ctrl+shift+k");
assert.equal(sn.shortcutLabel("ctrl+shift+k"), "Ctrl+Maj+K");
assert.equal(sn.shortcutLabel("shift+f4"), "Maj+F4");
for (const bad of ["", "k", "f5", "ctrl+k", "alt+k", "shift+k", "ctrl+alt+k", "ctrl+shift+c", "ctrl+shift+v", "alt+f4", "ctrl+f4", "shift+f11", "ctrl+f13", "ctrl+shift+a+b", "ctrl+shift+1", "ctrl+shift"])
  assert.throws(() => sn.parseShortcut(bad), undefined, bad);
const list = [snip("z", "z"), snip("a", "x", { shortcut: "ctrl+shift+k" })];
const ev = { ctrlKey: true, altKey: false, shiftKey: true, metaKey: false, key: "K" };
assert.equal(sn.findShortcut(list, ev)?.name, "a");
assert.equal(sn.findShortcut(list, { ...ev, altKey: true }), undefined);
assert.throws(() => sn.checked(snip("b", "y", { shortcut: "Ctrl+Maj+K" }), list), /« a »/);

const lib = [snip("Journal nginx", "tail -f /var/log/nginx/error.log", { category: "Web" }), snip("Redémarrer", "systemctl restart nginx", { category: "Services" }), snip("Charge", "uptime")];
const names = (q, c = "") => sn.search(lib, q, c).map((x) => x.name);
assert.deepEqual(names(""), ["Charge", "Redémarrer", "Journal nginx"]);
assert.deepEqual(names("NGINX journal"), ["Journal nginx"]);
assert.deepEqual(names("nginx", "Services"), ["Redémarrer"]);

const a = snip("Charge", "uptime\nfree -m", { enter: true, shortcut: "ctrl+shift+u", category: "Système", description: "Mémoire" });
const json = sn.exportSnippets([a]);
const { id: _, ...input } = a;
assert.deepEqual(sn.importSnippets(json, []), { add: [input], skipped: 0 });
assert.deepEqual(sn.importSnippets(json, [a]), { add: [], skipped: 1 });
const other = sn.importSnippets(json, [{ ...a, command: "w" }]).add[0];
assert.deepEqual([other.name, other.shortcut], ["Charge (2)", ""]);
for (const bad of ["", "[]", '{"format":"autre","version":1,"snippets":[]}', '{"format":"relay-snippets","version":2,"snippets":[]}', '{"format":"relay-snippets","version":1,"snippets":[{"name":"x"}]}'])
  assert.throws(() => sn.importSnippets(bad, []), undefined, bad);
console.log("ok - extraits");
