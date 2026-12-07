// Thin wrapper around the MyGo bridge.

export const isNative = () => typeof window !== "undefined" && !!window.mygo;

function runtime() {
  if (!window.mygo) {
    throw new Error("MyGo 运行时不可用，请从 PostGo 应用中打开界面");
  }
  return window.mygo;
}

export function call(method, ...args) {
  return runtime().call("API." + method, ...args);
}

export function callWith(method, args, options) {
  return runtime().callWith("API." + method, args, options);
}

export function on(event, listener) {
  return runtime().on(event, listener);
}

export const platform = () => (window.mygo ? window.mygo.platform : "web");
