"""Run an isolated smoke test against PostGo's actual desktop WebView."""

import base64
import hashlib
import http.server
import json
import os
from pathlib import Path
import socket
import subprocess
import tempfile
import threading
import time


ROOT = Path(__file__).resolve().parents[1]


class Fixture(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path == "/socket":
            key = self.headers["Sec-WebSocket-Key"]
            accept = base64.b64encode(hashlib.sha1((key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11").encode()).digest())
            self.send_response(101)
            self.send_header("Upgrade", "websocket")
            self.send_header("Connection", "Upgrade")
            self.send_header("Sec-WebSocket-Accept", accept.decode())
            self.end_headers()
            first, second = self.rfile.read(2)
            size = second & 127
            if first != 0x81 or second < 128 or size >= 126:
                raise ValueError("unexpected WebSocket message type")
            mask = self.rfile.read(4)
            data = bytes(byte ^ mask[i % 4] for i, byte in enumerate(self.rfile.read(size)))
            self.wfile.write(bytes([0x81, size]) + data + b"\x88\x02\x03\xe8")
            return
        if self.path == "/events":
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.end_headers()
            self.wfile.write(b"data: postgo-live-event\n\n")
            self.wfile.flush()
            time.sleep(4)
            return
        body = b'{"id":9007199254740993}'
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)


def rpc(address, method, **params):
    with socket.socket(socket.AF_UNIX) as client:
        client.settimeout(3)
        client.connect(str(address))
        client.sendall((json.dumps({"id": 1, "method": method, "params": params}) + "\n").encode())
        with client.makefile("rb") as response:
            message = json.loads(response.readline())
        if message.get("error"):
            raise RuntimeError(message["error"])
        return message["result"]


def wait_for(operation, process, description, seconds=25):
    deadline = time.monotonic() + seconds
    failure = None
    while time.monotonic() < deadline:
        if process.poll() is not None:
            raise RuntimeError(f"PostGo exited while waiting for {description}: {process.returncode}")
        try:
            value = operation()
            if value:
                return value
        except (OSError, ValueError, RuntimeError) as error:
            failure = error
        time.sleep(0.2)
    raise RuntimeError(f"Timed out waiting for {description}: {failure}")


def smoke():
    with tempfile.TemporaryDirectory(prefix="postgo-") as directory:
        base = Path(directory)
        executable = base / ("PostGo.exe" if os.name == "nt" else "PostGo")
        subprocess.run(["go", "build", "-tags", "postgo_smoke", "-o", executable, "."], cwd=ROOT, check=True)
        with http.server.ThreadingHTTPServer(("127.0.0.1", 0), Fixture) as fixture:
            threading.Thread(target=fixture.serve_forever, daemon=True).start()
            sample = base / "sample.http"
            sample.write_text(f"### Native smoke\nGET http://127.0.0.1:{fixture.server_port}/check\n", encoding="utf-8")
            channel = base / "app.sock"
            env = {**os.environ, "POSTGO_DATA_DIR": str(base / "data"), "MYGO_AUTOMATION": str(channel)}
            with subprocess.Popen([str(executable), str(sample)], cwd=ROOT, env=env) as app:
                try:
                    def evaluate(script):
                        return rpc(channel, "eval", script=script)["value"]

                    wait_for(lambda: rpc(channel, "windows").get("windows"), app, "the native window")
                    wait_for(lambda: evaluate("document.querySelector('.http-file-name')?.textContent === 'sample.http'"), app, "the file opened from the command line")
                    imported = json.dumps(json.dumps({
                        "openapi": "3.1.0", "info": {"title": "Smoke spec"},
                        "paths": {"/check": {"get": {"summary": "Check"}}},
                        "servers": [{"url": f"http://127.0.0.1:{fixture.server_port}"}],
                    }))
                    evaluate(f"return window.mygo.call('API.ImportSpecification', 'openapi', {imported}).then(result => result.collections.length === 1)")
                    wait_for(lambda: evaluate("return window.mygo.call('API.Collections').then(rows => rows.some(row => row.name === 'Smoke spec'))"),
                             app, "the workspace import bridge")
                    evaluate("document.querySelector('.http-actions .primary').click(); return true;")
                    wait_for(lambda: evaluate("document.body.innerText.includes('9007199254740993')"), app, "an exact JSON response in the WebView")
                    evaluate("document.querySelector('[data-section=history]').click(); return true;")
                    wait_for(lambda: evaluate("Boolean(document.querySelector('.history-row'))"), app, "the request history")
                    second = base / "second.rest"
                    second.write_text(sample.read_text(encoding="utf-8"), encoding="utf-8")
                    subprocess.run([str(executable), str(second)], cwd=ROOT, env={**env, "MYGO_AUTOMATION": ""}, timeout=10, check=True)
                    wait_for(lambda: evaluate("document.querySelector('.http-file-name')?.textContent === 'second.rest'"), app, "single-instance file forwarding")
                    evaluate("document.querySelector('.tab-new').click(); return true")
                    wait_for(lambda: evaluate("Boolean(document.querySelector('.url-input'))"), app, "a new request tab")
                    target = json.dumps(f"http://127.0.0.1:{fixture.server_port}/events")
                    evaluate(f"""
                        const field = document.querySelector('.url-input');
                        field.value = {target};
                        field.dispatchEvent(new Event('input'));
                        document.querySelector('.send-button').click();
                        return true;
                    """)
                    wait_for(lambda: evaluate("document.body.innerText.includes('正在接收事件流') && document.body.innerText.includes('postgo-live-event')"),
                             app, "a live SSE preview")
                    evaluate("document.querySelector('.send-button').click(); return true")
                    wait_for(lambda: evaluate("document.body.innerText.includes('postgo-live-event') && !document.body.innerText.includes('正在接收事件流')"),
                             app, "the partial SSE preview after cancel")
                    socket_url = json.dumps(f"ws://127.0.0.1:{fixture.server_port}/socket")
                    evaluate(f"""
                        const events = window.mygo.channel((event) => {{
                          if (event.type === 'open') window.mygo.call('plugin:websocket.Send', 'smoke-ws', 1, {{
                            type: 'text', text: 'native socket echo'
                          }});
                          if (event.type === 'text') window.__socketEcho = event.text;
                        }});
                        window.mygo.call('plugin:websocket.Connect', {{
                            id: 'smoke-ws', url: {socket_url}, protocols: [], headers: []
                        }}, events).finally(() => events.close());
                        return true;
                    """)
                    wait_for(lambda: evaluate("window.__socketEcho === 'native socket echo'"), app, "WebSocket echo")
                    evaluate("""
                        return (async () => {
                          const address = await window.mygo.call('NativeSmoke.GRPCFixture');
                          const channel = window.mygo.channel((message) => { window.__grpcResponse = message.json; });
                          const result = await window.mygo.call('API.InvokeGRPC', {
                            address, method: 'grpc.health.v1.Health/Check', json: '{}', metadata: []
                          }, '', channel);
                          channel.close();
                          return result.code === 'OK';
                        })();
                    """)
                    wait_for(lambda: evaluate("window.__grpcResponse?.includes('SERVING')"), app, "gRPC reflection and response")
                    wait_for(lambda: evaluate("""
                        return window.mygo.call('API.LoadSession').then(v => JSON.parse(v).tabs.some(tab =>
                          tab.kind === 'request' && tab.request.url.endsWith('/events')));
                    """), app, "the editor draft saved by the session bridge")
                    evaluate("setTimeout(() => window.mygo.call('NativeSmoke.Close'), 20); return true;")
                    if app.wait(timeout=10) != 0:
                        raise RuntimeError("PostGo failed to close normally")
                    print("PostGo native WebView, HTTP, SSE, WebSocket, gRPC, file forwarding, history and session verified.")
                finally:
                    if app.poll() is None:
                        app.terminate()
                    fixture.shutdown()


if __name__ == "__main__":
    smoke()
