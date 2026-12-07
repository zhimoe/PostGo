// A tab's editVersion tracks in-place edits from the request and HTTP editors.
// The stamp also captures replacements and changes made by saves and navigation.
export function captureSession(state, previous, serialize = JSON.stringify) {
  const layout = JSON.stringify({
    version: 1,
    activeTabId: state.activeTabId,
    ui: {
      section: state.ui.section,
      sidebarWidth: state.ui.sidebarWidth,
      responseHeight: state.ui.responseHeight,
      httpResultsHeight: state.ui.httpResultsHeight,
      expanded: state.ui.expanded,
    },
  });
  const tabs = new Map();
  for (const tab of state.tabs) {
    const saved = { id: tab.id, kind: tab.kind, title: tab.title, dirty: tab.dirty };
    const stamp = [tab.editVersion, tab.kind, tab.title, tab.dirty];
    if (tab.kind === "request") {
      Object.assign(saved, {
        collectionID: tab.collectionID || "", itemID: tab.itemID || "", origin: tab.origin || "",
        historyContext: tab.historyContext, request: tab.request,
      });
      stamp.push(saved.collectionID, saved.itemID, saved.origin, saved.historyContext,
        saved.request, saved.request.name, saved.request.url, saved.request.params);
    } else {
      saved.http = {
        path: tab.http.path || "", name: tab.http.name || "",
        content: tab.dirty || !tab.http.path ? tab.http.content : undefined,
        diskRevision: tab.http.diskRevision || "",
      };
      stamp.push(...Object.values(saved.http));
    }
    const old = previous?.tabs.get(tab.id);
    const same = old && stamp.length === old.stamp.length && stamp.every((value, i) => value === old.stamp[i]);
    tabs.set(tab.id, same ? old : { stamp, raw: serialize(saved) });
  }
  return { layout, tabs };
}

export function sessionDelta(current, acknowledged) {
  const order = [...current.tabs.keys()];
  const changed = Object.create(null);
  for (const [id, tab] of current.tabs) {
    if (tab.raw !== acknowledged?.tabs.get(id)?.raw) changed[id] = tab.raw;
  }
  if (current.layout === acknowledged?.layout && Object.keys(changed).length === 0 &&
      order.length === acknowledged.tabs.size && [...acknowledged.tabs.keys()].every((id, i) => id === order[i])) {
    return null;
  }
  return { layout: current.layout, order, changed };
}
