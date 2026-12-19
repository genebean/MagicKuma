// Run only in the disposable NixOS VM. Use Kuma's public Socket.IO API.
const { io } = require("socket.io-client");
const { once } = require("node:events");
const { readFileSync } = require("node:fs");
const assert = require("node:assert/strict");

const socket = io("http://127.0.0.1:3001", {
  transports: ["websocket"],
  reconnection: false,
  autoConnect: false,
});
const password = readFileSync("/run/mk-test/password", "utf8").trim();

function call(event, ...args) {
  return new Promise((resolve, reject) => {
    socket.timeout(5000).emit(event, ...args, (error, response) => {
      if (error || !response?.ok) {
        reject(new Error(event + " failed"));
        return;
      }
      resolve(response);
    });
  });
}

async function main() {
  const name = process.argv[2];
  const initial = once(socket, name === "setup" ? "setup" : "connect");
  socket.connect();
  await initial;
  if (name === "setup") {
    await call("setup", "operator", password);
    return;
  }
  const history = new Map();
  socket.on("heartbeatList", (id, samples) => history.set(String(id), samples));
  const list = once(socket, "monitorList");
  await call("login", { username: "operator", password });
  const [monitors] = await list;
  const match = Object.values(monitors).find(
    (monitor) => monitor.description === "Managed by MagicKuma: web/health",
  );
  assert.ok(match, "Waiting for the managed monitor");
  const { monitor } = await call("getMonitor", match.id);
  assert.equal(monitor.name, name);
  assert.equal(monitor.url, "http://127.0.0.1:8085/healthz");
  assert.equal(monitor.maxredirects, 0);
  // Require the oldest sample to survive both an edit and a cold restore.
  while (!history.has(String(match.id))) {
    await once(socket, "heartbeatList");
  }
  const samples = history.get(String(match.id));
  assert.ok(samples.length && samples[0].time, "Waiting for monitor history");
  console.log(JSON.stringify([monitor.id, samples[0].time]));
}

const timeout = setTimeout(() => process.exit(1), 12000);
main()
  .catch((error) => {
    console.error(error.message);
    process.exitCode = 1;
  })
  .finally(() => {
    clearTimeout(timeout);
    socket.close();
  });
