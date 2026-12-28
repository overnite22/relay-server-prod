// Tests unitaires de la disposition côte à côte : node --experimental-strip-types web/e2e/layout.test.mjs
import assert from "node:assert/strict";
import { assign, focused, paneCell, paneCount, remove, setMode, show, TABS } from "../src/layout.ts";

let t = setMode(TABS, "columns", ["a", "b", "c"], "b");
assert.deepEqual(t.panes, ["b", "a"]);
assert.equal(focused(t), "b");
t = setMode(t, "grid", ["a", "b", "c"], "b");
assert.deepEqual(t.panes, ["b", "a", "c", null]);
t = setMode({ ...t, focus: 2 }, "rows", ["a", "b", "c"], "c");
assert.deepEqual(t.panes, ["b", "c"]);
assert.equal(t.focus, 1);
assert.deepEqual(setMode(t, "columns", ["c"], "c").panes, ["c", null]);

t = setMode(TABS, "grid", ["a", "b", "c", "d"], "a");
t = assign(t, 3, "a");
assert.deepEqual(t.panes, ["d", "b", "c", "a"]);
assert.equal(t.focus, 3);
assert.deepEqual(assign(t, 0, null).panes, [null, "b", "c", "a"]);
assert.equal(assign(t, 9, "b"), t);

t = show(assign(t, 0, null), "e");
assert.deepEqual(t.panes, ["e", "b", "c", "a"]);
assert.equal(show(t, "c").focus, 2);
t = show({ ...t, focus: 1 }, "f");
assert.deepEqual(t.panes, ["e", "f", "c", "a"]);
assert.equal(show(TABS, "x"), TABS);

t = setMode(TABS, "columns", ["a", "b", "c"], "a");
t = remove(t, "a", ["a", "b", "c"]);
assert.deepEqual(t.panes, ["c", "b"]);
assert.deepEqual(remove(t, "c", ["b"]).panes, [null, "b"]);
assert.equal(remove(t, "zz", ["b"]), t);

assert.equal(paneCount("grid"), 4);
assert.deepEqual(paneCell("grid", 3), { row: 2, column: 2 });
assert.deepEqual(paneCell("columns", 1), { row: 1, column: 2 });
assert.deepEqual(paneCell("rows", 1), { row: 2, column: 1 });
console.log("ok - logique de disposition (web)");
