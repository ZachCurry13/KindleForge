// Tests for the page logic in script.js, run in Node with a stub document:
//   node --test tests/
// script.js is ES5 for the Kindle's old browser; nothing here changes it.
const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

function loadPage() {
  const noop = () => {};
  const node = () => ({ style: {}, appendChild: noop, addEventListener: noop, setAttribute: noop });
  const document = {
    location: { protocol: "http:" },
    documentElement: { style: {}, clientWidth: 758, clientHeight: 1024 },
    addEventListener: noop,
    getElementById: node,
    createElement: node,
    createTextNode: node,
  };
  const kindle = { appmgr: {}, chrome: {}, net: { ensureConnection: noop }, messaging: { receiveMessage: noop, sendMessage: noop, sendStringMessage: noop } };
  const ctx = { document, window: { addEventListener: noop, innerWidth: 758, innerHeight: 1024, kindle }, kindle, console, clearTimeout,
    setTimeout: (f, ms) => { const t = setTimeout(f, ms); t.unref(); return t; } }; // page timers must not keep the test alive
  ctx.window.document = document;
  vm.createContext(ctx);
  const src = fs.readFileSync(path.join(__dirname, "..", "KindleForge", "KindleForge", "script.js"), "utf8");
  vm.runInContext(src, ctx);
  return ctx;
}

const iso = (d) => d.toISOString().replace(/\.\d+Z$/, "Z"); // KFPM writes RFC 3339 without milliseconds
const ago = (ms) => iso(new Date(Date.now() - ms));
const HOUR = 3600 * 1000;

test("auto sync: first run, stale list, recent list, recent failed attempt", () => {
  const p = loadPage();
  vm.runInContext("catalog = null", p);
  assert.equal(p.shouldAutoSync(), true, "no catalog yet");
  p.catalog = { syncedAt: ago(2 * HOUR), attemptedAt: ago(2 * HOUR) };
  assert.equal(p.shouldAutoSync(), false, "fresh list");
  p.catalog = { syncedAt: ago(30 * HOUR), attemptedAt: ago(30 * HOUR) };
  assert.equal(p.shouldAutoSync(), true, "stale list");
  p.catalog = { syncedAt: ago(30 * HOUR), attemptedAt: ago(1 * HOUR) };
  assert.equal(p.shouldAutoSync(), false, "tried a moment ago: do not hammer");
  p.catalog = { syncedAt: ago(30 * HOUR), attemptedAt: ago(7 * HOUR) };
  assert.equal(p.shouldAutoSync(), true, "the last attempt is old enough to retry");
});

test("a Kindle clock that is behind never makes the list look stale", () => {
  const p = loadPage();
  assert.equal(p.ageMs(iso(new Date(Date.now() + 5 * HOUR))), 0);
});

test("where it went: plain sentences", () => {
  const p = loadPage();
  assert.equal(p.whereLines({}).length, 0);
  assert.equal(p.whereLines(null).length, 0);
  const lib = p.whereLines({ where: { checked: true, library: ["kuala.sh"] } });
  assert.equal(lib.length, 1);
  assert.match(lib[0], /Library: kuala\.sh/);
  const none = p.whereLines({ where: { checked: true } });
  assert.match(none[0], /Nothing new appeared/);
  assert.equal(p.whereLines({ where: { checked: false } }).length, 0);
  assert.equal(p.whereLines({ where: { library: ["a.sh"], kual: ["a"], terminal: ["a"], koreader: ["a.koplugin"], folders: ["a"] } }).length, 5);
});

test("paging: at least one page, rounds up", () => {
  const p = loadPage();
  assert.equal(p.pageCount(0), 1);
  assert.equal(p.pageCount(3), 1);
  assert.equal(p.pageCount(4), 2);
  assert.equal(p.pageCount(9), 3);
});

test("package ids that could reach a shell are refused by the page", () => {
  const p = loadPage();
  assert.equal(p.ID_RE.test("kuala"), true);
  assert.equal(p.ID_RE.test("x; rm -rf /mnt/us"), false);
  assert.equal(p.ID_RE.test("a$(b)"), false);
});

test("automatic update: only when switched on, newer, idle, and once per open", () => {
  const p = loadPage();
  const sent = [];
  p.sendKFPM = (a) => sent.push(a);
  p.renderAll = () => {};
  p.renderBanner = () => {};
  p.updateInfo = { auto: false, available: true, latest: "9", current: "1", checkedAt: ago(HOUR) };
  p.maybeAutoUpdate();
  assert.equal(sent.length, 0, "off: never by itself");
  p.updateInfo = { auto: true, available: false, latest: "1", current: "1", checkedAt: ago(HOUR) };
  p.maybeAutoUpdate();
  assert.equal(sent.length, 0, "nothing newer");
  p.updateInfo = { auto: true, available: true, latest: "9", current: "1", checkedAt: ago(HOUR) };
  p.maybeAutoUpdate();
  assert.deepEqual(sent, ["-A"]);
  vm.runInContext("busy = null", p);
  p.maybeAutoUpdate();
  assert.equal(sent.length, 1, "a failed try is not repeated in the same session");
});

test("automatic update: look for a release when the last check is old", () => {
  const p = loadPage();
  p.updateInfo = { auto: true, checkedAt: ago(7 * HOUR) };
  assert.equal(p.autoCheckDue(), true);
  p.updateInfo = { auto: true, checkedAt: ago(1 * HOUR) };
  assert.equal(p.autoCheckDue(), false);
  p.updateInfo = { auto: false, checkedAt: ago(70 * HOUR) };
  assert.equal(p.autoCheckDue(), false, "off: no checks of its own");
});
