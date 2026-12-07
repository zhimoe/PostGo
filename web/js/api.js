// Thin wrapper around the MyGo bridge.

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

export function callPlugin(method, ...args) {
  return runtime().call(method, ...args);
}

export function callPluginWith(method, args, options) {
  return runtime().callWith(method, args, options);
}

export function channel(listener) {
  return runtime().channel(listener);
}

export function on(event, listener) {
  return runtime().on(event, listener);
}
