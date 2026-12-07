import { call } from "./api.js";
import { button, el, field, input, modal, toast } from "./dom.js";
import { clone, findItem } from "./state.js";

export function collectRequests(items, result = []) {
  for (const item of items) {
    if (item.kind === "folder") collectRequests(item.items || [], result);
    else if (item.request) result.push({ id: item.id, name: item.name, request: clone(item.request) });
  }
  return result;
}

function wait(ms, signal) {
  return new Promise((resolve, reject) => {
    function abort() {
      clearTimeout(timer);
      reject(signal.reason);
    }
    const timer = setTimeout(() => {
      signal.removeEventListener("abort", abort);
      resolve();
    }, ms);
    signal.addEventListener("abort", abort, { once: true });
  });
}

export async function executeCollection(plan, options) {
  const { iterations, interval, signal, send, record } = options;
  let sent = 0;
  for (let iteration = 1; iteration <= iterations; iteration++) {
    for (const entry of plan) {
      signal.throwIfAborted();
      if (sent > 0 && interval > 0) await wait(interval, signal);
      signal.throwIfAborted();
      const row = { iteration, name: entry.name, method: entry.request.method };
      try {
        const response = await send(entry);
        row.status = response.status;
        row.durationMs = response.durationMs;
      } catch (err) {
        if (signal.aborted) throw signal.reason;
        row.error = err?.name === "AbortError" ? "已取消附件发送" :
          (entry.request.settings?.noLog ? "请求失败" : "请求失败，详情见历史");
      }
      record(row);
      sent++;
    }
  }
}

export function openCollectionRunner(collection, folderID, environmentID, send, onDone) {
  const folder = folderID ? findItem(collection.items, folderID) : null;
  if (folderID && !folder) {
    toast("文件夹不存在", "error");
    return;
  }
  const plan = collectRequests(folder?.items || collection.items || []);
  if (!plan.length) {
    toast("此处没有可运行的请求");
    return;
  }
  const iterations = input("1", { type: "number", min: 1, max: 100 });
  const interval = input("0", { type: "number", min: 0, max: 60000 });
  const status = el("p", { role: "status" }, `${plan.length} 个请求，按集合顺序运行`);
  const recent = el("tbody");
  const results = [];
  let controller;
  const exportButton = button("导出结果…", async () => {
    try {
      const saved = await call("SaveTextFile", "run-results.json", JSON.stringify(results, null, 2));
      if (saved) toast("已导出运行结果", "success");
    } catch (err) {
      toast(err.message || "无法导出运行结果", "error");
    }
  }, { disabled: true });
  const stopButton = button("停止", () => controller?.abort(), { disabled: true });
  const runButton = button("运行", async () => {
    if (controller) return;
    const count = Number(iterations.value);
    const delay = Number(interval.value);
    if (!Number.isInteger(count) || count < 1 || count > 100 || !Number.isInteger(delay) || delay < 0 || delay > 60000 ||
        count * plan.length > 5000) {
      status.textContent = "迭代次数为 1–100，间隔为 0–60000 毫秒，合计最多 5000 个请求。";
      return;
    }
    controller = new AbortController();
    const signal = controller.signal;
    const scope = { collectionId: collection.id, exactEnvironment: true, environmentId: environmentID, freezeAuth: true };
    const total = count * plan.length;
    let runId;
    results.length = 0;
    recent.replaceChildren();
    runButton.disabled = exportButton.disabled = true;
    stopButton.disabled = false;
    status.textContent = `已完成 0 / ${total}`;
    try {
      runId = await call("BeginRun", scope);
      await executeCollection(plan, {
        iterations: count, interval: delay, signal,
        send: (entry) => send(entry.request, { ...scope, itemId: entry.id, runId, source: "runner" }, signal),
        record: (row) => {
          results.push(row);
          status.textContent = `已完成 ${results.length} / ${total}`;
          recent.prepend(el("tr", {}, el("td", {}, String(row.iteration)),
            el("td", {}, row.method + " " + row.name), el("td", {}, row.error || String(row.status)),
            el("td", {}, row.durationMs === undefined ? "" : row.durationMs + " ms")));
          if (recent.childElementCount > 100) recent.lastElementChild.remove();
        },
      });
    } catch (err) {
      status.textContent = signal.aborted ? `已停止，完成 ${results.length} / ${total}` : err.message;
    } finally {
      if (runId) await call("EndRun", runId).catch(() => {});
      onDone?.();
      controller = null;
      runButton.disabled = false;
      stopButton.disabled = true;
      exportButton.disabled = results.length === 0;
    }
  }, { variant: "primary" });
  modal({
    title: "运行 " + (folder?.name || collection.name),
    width: "740px",
    body: el("div", { class: "form" },
      el("div", { class: "form-grid two" }, field("迭代次数", iterations), field("请求间隔（毫秒）", interval)),
      el("div", { class: "inline-field" }, runButton, stopButton, exportButton),
      status,
      el("table", { class: "data-table" },
        el("thead", {}, el("tr", {}, ...["迭代", "请求", "结果", "耗时"].map((name) => el("th", {}, name)))),
        recent)),
    onClose: () => controller?.abort(),
    actions: [{ label: "关闭" }],
  });
}
