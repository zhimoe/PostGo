import { call, callWith, channel } from "./api.js";
import { button, el, field, input, modal, textarea, toast, fileBaseName } from "./dom.js";
import { parseHeaderLines } from "./socket.js";

export function openGRPC() {
  const address = input("", { placeholder: "https://api.example.com:443" });
  const method = input("", { placeholder: "demo.Greeter/SayHello" });
  const metadata = textarea("", { rows: 3, placeholder: "authorization: Bearer …" });
  const request = textarea("{}", { rows: 5, class: "code-input" });
  const descriptor = input("使用服务反射", { readonly: true });
  const result = el("div", { class: "socket-messages" });
  const status = el("p", { role: "status" }, "就绪");
  let descriptorPath = "";
  let controller;

  const pick = button("选择描述符…", async () => {
    try {
      const path = await call("PickFile", "选择包含依赖的 protobuf 描述符文件");
      if (!path) return;
      descriptorPath = path;
      descriptor.value = fileBaseName(path);
    } catch (err) {
      toast(err.message || "无法读取描述符", "error");
    }
  }, { variant: "ghost" });
  const clear = button("使用反射", () => {
    descriptorPath = "";
    descriptor.value = "使用服务反射";
  }, { variant: "ghost" });

  const cancel = button("取消请求", () => controller?.abort(), { disabled: true });
  const send = button("调用", async () => {
    if (controller) return;
    controller = new AbortController();
    cancel.disabled = false;
    send.disabled = true;
    status.textContent = "正在调用…";
    result.replaceChildren();
    let count = 0;
    let msgChannel;
    try {
      msgChannel = channel((message) => {
        count++;
        status.textContent = `已收到 ${count} 条消息`;
        result.prepend(el("div", { class: "socket-message" },
          el("pre", { class: "mono wrap" }, message.json),
          message.truncated ? el("span", { class: "muted small" }, "预览超过 256 KiB，已截断") : null));
        if (result.childElementCount > 30) result.lastElementChild.remove();
      });
      const options = {
        address: address.value, method: method.value, json: request.value,
        metadata: parseHeaderLines(metadata.value),
      };
      const response = await callWith("InvokeGRPC", [options, descriptorPath, msgChannel], { signal: controller.signal });
      status.textContent = `${response.code} · ${response.durationMs} ms · ${count} 条消息` +
        (response.message ? " · " + response.message : "");
    } catch (err) {
      status.textContent = controller.signal.aborted ? "已取消" : err.message || "gRPC 调用失败";
    } finally {
      msgChannel?.close();
      controller = null;
      send.disabled = false;
      cancel.disabled = true;
    }
  }, { variant: "primary" });

  modal({
    title: "gRPC",
    width: "780px",
    body: el("div", { class: "form" },
      el("div", { class: "form-grid two" }, field("服务地址", address), field("方法", method)),
      field("方法描述符", el("div", { class: "inline-field" }, descriptor, pick, clear)),
      field("Metadata", metadata),
      field("请求 JSON", request),
      el("div", { class: "inline-field" }, send, cancel, status),
      result),
    onClose: () => controller?.abort(),
    actions: [{ label: "关闭" }],
  });
}
