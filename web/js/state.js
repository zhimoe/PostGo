import { uid, buildURL } from "./dom.js";

export const state = {
  boot: null,
  version: "",
  platform: "darwin",
  dataDir: "",
  collections: [],
  environments: [],
  activeEnvironment: "",
  globals: [],
  history: [],
  historyTotal: 0,
  historyMatchTotal: 0,
  recentHTTP: [],
  settings: { timeoutSec: 30, followRedirects: true, verifyTLS: true, proxyUrl: "", theme: "system", maxHistory: 200 },
  tabs: [],
  activeTabId: null,
  ui: {
    section: "collections",
    search: "",
    sidebarWidth: 300,
    responseHeight: 0,
    expanded: {},
    historySearch: "",
  },
  ready: false,
};

export function findCollection(id) {
  return state.collections.find((collection) => collection.id === id) || null;
}

export function findItem(items, id) {
  for (const item of items || []) {
    if (item.id === id) return item;
    const nested = findItem(item.items, id);
    if (nested) return nested;
  }
  return null;
}

export function findRequest(collectionID, itemID) {
  const collection = findCollection(collectionID);
  if (!collection) return null;
  return findItem(collection.items, itemID);
}

export function findCollectionOfItem(itemID) {
  for (const collection of state.collections) {
    if (findItem(collection.items, itemID)) return collection;
  }
  return null;
}

export function parentOf(itemID) {
  function walk(items, parentID) {
    for (const item of items || []) {
      if (item.id === itemID) return parentID;
      const found = walk(item.items, item.id);
      if (found !== null) return found;
    }
    return null;
  }
  return walk(state.collections, null);
}

export function flattenRequests(collection) {
  const out = [];
  function walk(items, path) {
    for (const item of items || []) {
      if (item.kind === "request" && item.request) {
        out.push({ item, request: item.request, path });
      } else if (item.kind === "folder") {
        walk(item.items, [...path, item.name]);
      }
    }
  }
  walk(collection.items, [collection.name]);
  return out;
}

export function allRequests() {
  return state.collections.flatMap((collection) => flattenRequests(collection));
}

export function newRow(overrides = {}) {
  return { id: uid("row"), key: "", value: "", description: "", enabled: true, kind: "text", ...overrides };
}

export function displayVariable(sources, name) {
  for (const rows of sources) {
    if (!rows) continue;
    for (let i = rows.length - 1; i >= 0; i--) {
      const row = rows[i];
      if (row.enabled && row.key === name) {
        return { value: row.secret ? "••••••" : row.value, defined: true };
      }
    }
  }
  return { value: "", defined: false };
}

export function newRequest(overrides = {}) {
  return {
    id: "",
    name: "新建请求",
    method: "GET",
    url: "",
    params: [],
    headers: [],
    body: { type: "none", raw: "", lang: "json", formData: [], urlEncoded: [], file: "", graphql: { query: "", variables: "" } },
    auth: { type: "none", username: "", password: "", token: "", key: "", value: "", in: "header" },
    settings: {},
    description: "",
    ...overrides,
  };
}

export function clone(value) {
  return structuredClone(value);
}

export function normalizeRequest(request) {
  request.method = (request.method || "GET").toUpperCase();
  request.params = (request.params || []).map((row) => ({ ...newRow(), ...row, id: row.id || uid("row") }));
  request.headers = (request.headers || []).map((row) => ({ ...newRow(), ...row, id: row.id || uid("row") }));
  request.body = request.body || { type: "none" };
  request.body.type = request.body.type || "none";
  request.body.formData = (request.body.formData || []).map((row) => ({ ...newRow(), ...row, id: row.id || uid("row"), kind: row.kind || "text" }));
  request.body.urlEncoded = (request.body.urlEncoded || []).map((row) => ({ ...newRow(), ...row, id: row.id || uid("row") }));
  request.body.graphql = request.body.graphql || { query: "", variables: "" };
  request.auth = request.auth || { type: "none" };
  request.auth.type = request.auth.type || "none";
  request.settings = request.settings || {};
  if (request.params.length && request.url && !request.url.includes("?")) {
    request.url = buildURL(request.url, request.params);
  }
  return request;
}

export function activeTab() {
  return state.tabs.find((tab) => tab.id === state.activeTabId) || null;
}

export function tabForItem(collectionID, itemID) {
  return state.tabs.find((tab) => tab.kind === "request" && tab.collectionID === collectionID && tab.itemID === itemID) || null;
}

export function tabForHTTP(path) {
  if (!path) return null;
  return state.tabs.find((tab) => tab.kind === "http" && tab.http?.path === path) || null;
}

export function makeRequestTab(request, opts = {}) {
  return normalizeTab({
    id: uid("tab"),
    kind: "request",
    title: request.name || opts.title || "请求",
    request: normalizeRequest(clone(request)),
    collectionID: opts.collectionID || "",
    itemID: opts.itemID || "",
    saveTarget: opts.saveTarget || null,
    origin: opts.origin || "collection",
    dirty: !!opts.dirty,
    editVersion: 0,
    response: null,
    error: "",
    sending: false,
    responseView: "pretty",
    responseTab: "body",
    warnings: [],
    abort: null,
  });
}

export function makeHTTPTab(file, opts = {}) {
  return normalizeTab({
    id: uid("tab"),
    kind: "http",
    title: file.name || "未命名.http",
    http: {
      path: file.path || "",
      name: file.name || "未命名.http",
      content: file.content || "",
      parsed: file,
      diskRevision: file.diskRevision || "",
    },
    dirty: !!opts.dirty,
    editVersion: 0,
    results: [],
    activeResult: -1,
    running: false,
    runAbort: null,
    responseTab: "body",
    responseView: "pretty",
  });
}

function normalizeTab(tab) {
  if (tab.kind === "request") {
    tab.request = normalizeRequest(tab.request);
    if (!tab.title) tab.title = tab.request.name || "请求";
  }
  return tab;
}

export function requestFromHistory(entry) {
  const request = normalizeRequest(clone(entry.request));
  request.id = "";
  return request;
}

export function saveTargetFor(collectionID, parentID) {
  return { collectionID, parentID: parentID || "" };
}
