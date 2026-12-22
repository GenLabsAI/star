// Puts the daemon's web UI and the stub Star bridge on one origin, so the
// page can call the bridge without cross-origin trouble. Only the proof uses
// this: the real app talks to its main process, not to HTTP.
//
//   node preview-proxy.mjs 3030 6768 6799
import { createServer, request } from "node:http";
import { connect } from "node:net";

const [port, daemonPort, bridgePort] = process.argv.slice(2).map(Number);

function targetFor(url) {
  if (url.startsWith("/bridge/")) {
    return { port: bridgePort, path: url.slice("/bridge".length) };
  }
  return { port: daemonPort, path: url };
}

const server = createServer((req, res) => {
  const target = targetFor(req.url ?? "/");
  const upstream = request(
    { host: "127.0.0.1", port: target.port, path: target.path, method: req.method, headers: req.headers },
    (upstreamRes) => {
      res.writeHead(upstreamRes.statusCode ?? 502, upstreamRes.headers);
      upstreamRes.pipe(res);
    },
  );
  upstream.on("error", () => {
    res.statusCode = 502;
    res.end("bad gateway");
  });
  req.pipe(upstream);
});

// The daemon's API is a WebSocket; pass the upgrade straight through.
server.on("upgrade", (req, socket, head) => {
  const target = targetFor(req.url ?? "/");
  const upstream = connect(target.port, "127.0.0.1", () => {
    const headers = Object.entries(req.headers)
      .map(([key, value]) => `${key}: ${value}`)
      .join("\r\n");
    upstream.write(`${req.method} ${target.path} HTTP/1.1\r\n${headers}\r\n\r\n`);
    if (head?.length) upstream.write(head);
    upstream.pipe(socket);
    socket.pipe(upstream);
  });
  upstream.on("error", () => socket.destroy());
  socket.on("error", () => upstream.destroy());
});

server.listen(port, "0.0.0.0", () => {
  console.log(`proxy on ${port}: / -> ${daemonPort}, /bridge -> ${bridgePort}`);
});
