import assert from "node:assert/strict";
import { registerHooks } from "node:module";
import test from "node:test";

globalThis.document = { getElementById: () => null };
globalThis.window = { crypto: globalThis.crypto, mygo: {} };
const appURL = new URL("../web/app.js", import.meta.url).href;
const hook = registerHooks({
  load(url, context, nextLoad) {
    const result = nextLoad(url, context);
    if (url !== appURL) return result;
    const source = String(result.source).replace(
      /\bboot\(\);\s*$/,
      "export { runHTTPAll, saveHTTP, restoreSession };",
    );
    return { ...result, source };
  },
});
const { runHTTPAll, saveHTTP, restoreSession } = await import(appURL);
hook.deregister();
const { state, displayVariable } = await import("../web/js/state.js");
const { prettyJSON, buildURL, parseQuery } = await import("../web/js/dom.js");
const { syncParams } = await import("../web/js/requestview.js");
const { captureSession, sessionDelta } = await import("../web/js/session.js");
const { collectRequests, executeCollection } = await import("../web/js/runner.js");
const { parseHeaderLines } = await import("../web/js/socket.js");

test("protocol headers preserve repeated values and split on their first colon", () => {
  for (const delimiter of ["\n", "\r\n"]) {
    for (const value of ["one:two", "application/json", "中文: test", ""]) {
      assert.deepEqual(parseHeaderLines(["x-fixture: " + value, "x-fixture: second", ""].join(delimiter)),
        [["x-fixture", value], ["x-fixture", "second"]]);
    }
  }
  assert.throws(() => parseHeaderLines("bad key: ignored"));
  assert.throws(() => parseHeaderLines("missing separator"));
});

test("variable previews honor scope and last enabled entry while masking secrets", () => {
  for (let count = 1; count < 10; count++) {
    const rows = Array.from({ length: count }, (_, i) => ({ key: "name", value: "value" + i, enabled: true }));
    const outer = [{ key: "name", value: "global", enabled: true }];
    const last = rows.at(-1);
    const sources = [rows, outer];
    assert.deepEqual(displayVariable(sources, "name"), { value: last.value, defined: true });
    last.secret = true;
    assert.deepEqual(displayVariable(sources, "name"), { value: "••••••", defined: true });
    last.enabled = false;
    assert.equal(displayVariable(sources, "name").value, count > 1 ? rows.at(-2).value : "global");
  }
});

test("session patches serialize modified tabs only and keep unacknowledged edits", () => {
  for (let count = 1; count < 12; count++) {
    const initial = {
      ui: { section: "collections" },
      activeTabId: "tab-0",
      tabs: Array.from({ length: count }, (_, i) => ({
        id: "tab-" + i, kind: "request", editVersion: 0, request: { name: "r" + i, body: { raw: "initial" } },
      })),
    };
    const acknowledged = captureSession(initial);
    const edited = initial.tabs[Math.floor(count / 2)];
    edited.request.body.raw = "intermediate";
    edited.editVersion++;
    const serialized = [];
    const first = captureSession(initial, acknowledged, (tab) => { serialized.push(tab.id); return JSON.stringify(tab); });
    edited.request.body.raw = "new value";
    edited.editVersion++;
    const second = captureSession(initial, first);
    const delta = sessionDelta(second, acknowledged);
    assert.deepEqual(serialized, [edited.id]);
    assert.deepEqual(Object.keys(delta.changed), [edited.id]);
    assert.equal(JSON.parse(delta.changed[edited.id]).request.body.raw, "new value");
    assert.equal(sessionDelta(second, second), null);
    initial.tabs.reverse();
    const reordered = captureSession(initial, second);
    if (initial.tabs.length > 1) {
      assert.deepEqual(sessionDelta(reordered, second).order, initial.tabs.map((tab) => tab.id));
      assert.equal(Object.keys(sessionDelta(reordered, second).changed).length, 0);
    }
  }
});

test("collection runs preserve depth-first order and stop before the next request", async () => {
  for (let iterations = 1; iterations <= 6; iterations++) {
    const request = (id) => ({ id, name: id, request: { method: "GET", url: "/" + id } });
    const items = [request("a"), { kind: "folder", items: [request("b"), { kind: "folder", items: [request("c")] }] }, request("d")];
    const plan = collectRequests(items);
    items[0].request.url = "/changed";
    assert.equal(plan[0].request.url, "/a");
    const controller = new AbortController();
    const observed = [];
    const recorded = [];
    const promise = executeCollection(plan, {
      iterations, interval: 0, signal: controller.signal,
      send: async (entry) => {
        observed.push(entry.id);
        if (observed.length === iterations * 4 - 1) controller.abort();
        return { status: 200, durationMs: 1 };
      },
      record: (row) => recorded.push(row),
    });
    await assert.rejects(promise, { name: "AbortError" });
    assert.deepEqual(observed, Array.from({ length: iterations }, () => ["a", "b", "c", "d"]).flat().slice(0, -1));
    assert.deepEqual(recorded.map((row) => row.name), observed);
  }
});

test("pretty JSON preserves large integers, numeric lexemes and duplicate keys", () => {
  assert.equal(
    prettyJSON('{"id":9007199254740993,"id":1e+30,"text":"a\\nb"}'),
    '{\n  "id": 9007199254740993,\n  "id": 1e+30,\n  "text": "a\\nb"\n}',
  );
});

test("URL edits retain descriptions and disabled rows", () => {
  const enabled = { id: "1", key: "q", value: "old", description: "keep", enabled: true };
  const disabled = { id: "2", key: "debug", value: "yes", enabled: false };
  const tab = { request: { url: "http://localhost/?q=new&tag=1&tag=2", params: [enabled, disabled] } };
  assert.equal(syncParams(tab), true);
  assert.deepEqual(tab.request.params[0], { ...enabled, value: "new" });
  assert.deepEqual(tab.request.params.slice(1, 3).map((row) => row.value), ["1", "2"]);
  assert.equal(tab.request.params[3], disabled);
});

test("an in-flight HTTP file save preserves edits made after pressing Save", async () => {
  const pending = Promise.withResolvers();
  const tab = {
    kind: "http",
    dirty: true,
    editVersion: 1,
    http: { path: "/tmp/sample.http", content: "earlier", diskRevision: "before" },
  };
  window.mygo.call = (method, path, content, revision) => {
    if (method === "API.ParseHTTPText") return Promise.resolve({});
    assert.deepEqual([method, path, content, revision], ["API.SaveHTTPFile", "/tmp/sample.http", "earlier", "before"]);
    return pending.promise;
  };
  const saving = saveHTTP(tab);
  tab.editVersion++;
  tab.http.content = "latest edit";
  pending.resolve({ path: "/tmp/sample.http", name: "sample.http", content: "earlier", diskRevision: "after" });
  await saving;
  clearTimeout(tab._parseTimer);
  assert.equal(tab.http.content, "latest edit");
  assert.equal(tab.http.diskRevision, "after");
  assert.equal(tab.dirty, true);
});

test("batch snapshots are captured once and pending parses block duplicate runs", async () => {
  const parsing = Promise.withResolvers();
  const firstSend = Promise.withResolvers();
  const tab = { id: "tab1", kind: "http", http: { path: "", content: "original" }, results: [] };
  const sends = [];
  const scopes = [];
  window.mygo.call = async (method, input) => {
    switch (method) {
      case "API.ParseHTTPText": return parsing.promise;
      case "API.BeginRun": scopes.push(input); return "run-id";
      case "API.AttachmentPaths": return [];
      case "API.EndRun": return null;
      case "API.HistoryPage": return { entries: [], total: 0 };
      default: throw new Error(method);
    }
  };
  window.mygo.callWith = async (_method, args) => {
    sends.push(args[1]);
    if (sends.length === 1) await firstSend.promise;
    return { status: 200 };
  };
  state.activeEnvironment = "initial-env";
  const initial = runHTTPAll(tab);
  const duplicate = runHTTPAll(tab);
  state.activeEnvironment = "other-env";
  parsing.resolve({
    fileVars: { target: "http://localhost/original" },
    requests: [
      { index: 0, request: { method: "POST", url: "{{target}}" } },
      { index: 1, request: { method: "GET", url: "{{target}}" } },
    ],
  });
  await new Promise(setImmediate);
  tab.http.content = "newer";
  firstSend.resolve();
  await Promise.all([initial, duplicate]);
  assert.equal(sends.length, 2);
  assert.equal(scopes.length, 1);
  assert.equal(scopes[0].environmentId, "initial-env");
  assert.equal(scopes[0].fileVars.target, "http://localhost/original");
  assert.ok(sends.every(({ runId }) => runId === "run-id"));
});

test("session refreshes saved files from disk and retains dirty drafts", async () => {
  state.tabs = [];
  const path = "/tmp/fixture.http";
  const tabs = [
    { id: "saved", kind: "http", dirty: false, http: { path, content: "old disk text" } },
    { id: "draft", kind: "http", dirty: true, http: { path, content: "latest draft", diskRevision: "old" } },
  ];
  window.mygo.call = async (method, content) => {
    if (method === "API.LoadSession") return JSON.stringify({ tabs });
    if (method === "API.ReadHTTPFile") return { path, content: "updated on disk", diskRevision: "new" };
    if (method === "API.ParseHTTPText") return { path, content };
    throw new Error(method);
  };
  await restoreSession();
  assert.equal(state.tabs[0].http.content, "updated on disk");
  assert.equal(state.tabs[1].http.content, "latest draft");
  assert.equal(state.tabs[1].http.diskRevision, "old");
});

test("buildURL and parseQuery round-trip templates, hashes, and repeated keys", () => {
  for (const hash of ["", "#sec", "#a?b=1"]) {
    const rows = [
      { key: "k", value: "{{var}}", enabled: true },
      { key: "k", value: "a b+c", enabled: true },
      { key: "off", value: "ignored", enabled: false },
    ];
    const url = buildURL("https://example.test/p" + hash, rows);
    assert.ok(url.endsWith(hash));
    assert.ok(url.includes("k={{var}}"));
    const parsed = parseQuery(url);
    assert.equal(parsed.length, 2);
    assert.deepEqual(parsed.map((p) => [p.key, p.value]), [["k", "{{var}}"], ["k", "a b+c"]]);
  }
});

test("sessionDelta emits deletion when tab order shrinks with empty changed map", () => {
  const s1 = captureSession({
    tabs: [
      { id: "t1", kind: "request", request: { url: "https://a.test" } },
      { id: "t2", kind: "request", request: { url: "https://b.test" } },
    ],
    activeTabId: "t1",
    ui: { sidebarWidth: 300 },
  });
  const s2 = captureSession({
    tabs: [{ id: "t1", kind: "request", request: { url: "https://a.test" } }],
    activeTabId: "t1",
    ui: { sidebarWidth: 300 },
  }, s1);
  const delta = sessionDelta(s2, s1);
  assert.ok(delta !== null);
  assert.deepEqual(delta.order, ["t1"]);
  assert.deepEqual(Object.keys(delta.changed), []);
});

test("executeCollection handles non-abort errors, noLog wording, and interval abort", async () => {
  const controller = new AbortController();
  const recorded = [];
  const plan = [
    { id: "1", name: "NoLog", request: { method: "GET", settings: { noLog: true } } },
    { id: "2", name: "AttachCancel", request: { method: "POST", settings: {} } },
    { id: "3", name: "NeverReached", request: { method: "GET", settings: {} } },
  ];
  await assert.rejects(executeCollection(plan, {
    iterations: 1,
    interval: 200,
    signal: controller.signal,
    send: async (entry) => {
      if (entry.id === "1") throw new Error("network boom");
      if (entry.id === "2") {
        setTimeout(() => controller.abort(new Error("stopped")), 10);
        const e = new Error("cancelled");
        e.name = "AbortError";
        throw e;
      }
      return { status: 200, durationMs: 1 };
    },
    record: (row) => recorded.push(row),
  }));
  assert.equal(recorded.length, 2);
  assert.equal(recorded[0].error, "请求失败");
  assert.equal(recorded[1].error, "已取消附件发送");
});

test("prettyJSON handles deep nesting, punctuation inside strings, and invalid JSON", () => {
  const deep = "[".repeat(140) + "]".repeat(140);
  assert.equal(prettyJSON(deep), deep);
  assert.equal(prettyJSON("{not json"), "{not json");
  const tricky = '{"a":"{ [ ] , : }","empty":{},"arr":[]}';
  assert.deepEqual(JSON.parse(prettyJSON(tricky)), JSON.parse(tricky));
});
