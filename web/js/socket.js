import { callPlugin, callPluginWith, channel } from "./api.js";
import { button, el, field, input, modal, textarea, toast, uid } from "./dom.js";

const maxSize = 1 << 20;
const maxPreview = 4096;

export function parseHeaderLines(text) {
  const pairs = [];
  for (const line of text.split(/\r?\n/)) {
    if (!line.trim()) continue;
    const separator = line.indexOf(":");
    const key = line.slice(0, separator).trim();
    if (separator < 1 || !/^[!#$%&'*+.^_`|~0-9A-Za-z-]+$/.test(key)) throw new Error("请求头格式应为 Name: value");
    pairs.push([key, line.slice(separator + 1).trim()]);
  }
  return pairs;
}

export function openSocket() {
  const address = input("", { placeholder: "wss://api.example.com/events" });
  const headers = textarea("", { rows: 3, placeholder: "Authorization: Bearer …" });
  const protocols = input("", { placeholder: "graphql-transport-ws" });
  const message = textarea("", { rows: 4 });
  const status = el("p", { role: "status" }, "未连接");
  const log = el("div", { class: "socket-messages" });
  const binary = el("input", { type: "checkbox" });
  let connection;

  function append(type, text) {
    const preview = text.length > maxPreview ? text.slice(0, maxPreview) + "…" : text;
    log.prepend(el("div", { class: "socket-message" },
      el("span", { class: "muted small" }, new Date().toLocaleTimeString() + " " + type),
      el("pre", { class: "mono wrap" }, preview)));
    if (log.childElementCount > 150) log.lastElementChild.remove();
  }

  function refresh() {
    const connected = connection?.ready === true;
    connect.disabled = !!connection;
    disconnect.disabled = !connection || connection.closing;
    send.disabled = !connected || connection.closing;
    address.disabled = protocols.disabled = headers.disabled = !!connection;
  }

  const connect = button("连接", async () => {
    if (connection) return;
    try {
      const url = new URL(address.value.trim());
      if (!["ws:", "wss:"].includes(url.protocol) || url.hash || url.username || url.password) {
        throw new Error("请输入 ws 或 wss URL，认证信息可写入请求头");
      }
      const subprotocols = protocols.value.split(",").map((value) => value.trim()).filter(Boolean);
      if (new Set(subprotocols).size !== subprotocols.length ||
          subprotocols.some((value) => !/^[!#$%&'*+.^_`|~0-9A-Za-z-]+$/.test(value))) {
        throw new Error("子协议需要唯一且以逗号分隔");
      }
      const request = { id: uid("socket"), url: url.href, protocols: subprotocols, headers: parseHeaderLines(headers.value) };
      const current = { id: request.id, seq: 0, controller: new AbortController() };
      connection = current;
      status.textContent = "正在连接…";
      refresh();
      current.events = channel((event) => {
        if (connection !== current) return;
        if (event.type === "open") {
          current.ready = true;
          status.textContent = event.protocol ? "已连接 · " + event.protocol : "已连接";
          refresh();
        } else if (event.type === "text") {
          append("收到文本", event.text || "");
        } else if (event.type === "binary") {
          append("收到二进制（Base64）", event.data || "");
        } else if (event.type === "close") {
          status.textContent = event.error || `已断开 (${event.code || 1000}) ${event.reason || ""}`;
        }
      });
      const timeout = setTimeout(() => {
        if (!current.ready) {
          status.textContent = "连接握手超时";
          current.controller.abort();
        }
      }, 30000);
      try {
        await callPluginWith("plugin:websocket.Connect", [request, current.events], { signal: current.controller.signal });
      } finally {
        clearTimeout(timeout);
        clearTimeout(current.closeTimer);
        current.events.close();
        if (connection === current) {
          connection = null;
          refresh();
        }
      }
    } catch (err) {
      if (err.name !== "AbortError") status.textContent = err.message || "连接失败";
      if (connection && !connection.events) {
        connection = null;
        refresh();
      }
    }
  }, { variant: "primary" });

  const disconnect = button("断开", async () => {
    const current = connection;
    if (!current || current.closing) return;
    current.closing = true;
    refresh();
    if (!current.ready) {
      status.textContent = "已取消连接";
      current.controller.abort();
      return;
    }
    current.closeTimer = setTimeout(() => {
      if (connection === current) {
        current.controller.abort();
        status.textContent = "已强制断开";
      }
    }, 3000);
    try {
      await callPlugin("plugin:websocket.Send", current.id, ++current.seq, { type: "close", code: 1000 });
    } catch {
      clearTimeout(current.closeTimer);
      current.controller.abort();
      status.textContent = "已断开";
    }
  }, { disabled: true });

  const send = button("发送消息", async () => {
    const current = connection;
    if (!current?.ready || current.closing) return;
    const data = message.value;
    try {
      let payload = { type: "text", text: data };
      if (binary.checked) {
        const encoded = data.trim();
        if (encoded.length > Math.ceil(maxSize / 3) * 4) {
          throw new Error("消息超过 1 MiB");
        }
        const raw = atob(encoded);
        if (raw.length > maxSize) throw new Error("消息超过 1 MiB");
        payload = { type: "binary", data: btoa(raw) };
      } else if (new TextEncoder().encode(data).length > maxSize) {
        throw new Error("消息超过 1 MiB");
      }
      await callPlugin("plugin:websocket.Send", current.id, ++current.seq, payload);
      append(payload.type === "binary" ? "发送二进制（Base64）" : "发送文本", data);
    } catch (err) {
      toast(err.message || "发送失败", "error");
    }
  }, { disabled: true });

  modal({
    title: "WebSocket",
    width: "760px",
    body: el("div", { class: "form" },
      field("URL", address),
      field("子协议", protocols),
      field("请求头", headers),
      el("div", { class: "inline-field" }, connect, disconnect, status),
      field("消息", message),
      el("div", { class: "inline-field" }, send, el("label", { class: "checkbox-row" }, binary, "二进制（Base64）")),
      log),
    actions: [{ label: "关闭" }],
    onClose: () => connection?.controller.abort(),
  });
}
