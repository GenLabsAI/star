// Small control client for the proof stub. Usage:
//   node api_drive.mjs baseline <device>
//   node api_drive.mjs activity <thread_id> <title> <text>
//   node api_drive.mjs seen <device> <thread_id>
//   node api_drive.mjs unread <device>
//   node api_drive.mjs state
const BASE = process.env.FAKE_BASE || "http://127.0.0.1:4780";
const [cmd, ...args] = process.argv.slice(2);

async function call(method, path, body, device) {
  const headers = { "Content-Type": "application/json" };
  if (device) headers["X-Star-Device-Id"] = device;
  const response = await fetch(BASE + path, {
    method,
    headers,
    body: body ? JSON.stringify(body) : undefined,
  });
  const text = await response.text();
  let parsed;
  try {
    parsed = JSON.parse(text);
  } catch {
    parsed = text;
  }
  return { status: response.status, body: parsed };
}

let result;
if (cmd === "baseline") result = await call("POST", "/__proof/baseline", null, args[0]);
else if (cmd === "activity")
  result = await call("POST", "/__proof/activity", {
    thread_id: args[0],
    title: args[1],
    text: args[2],
  });
else if (cmd === "seen")
  result = await call("POST", "/__proof/seen", { thread_id: args[1] }, args[0]);
else if (cmd === "unread") result = await call("GET", "/__proof/unread", null, args[0]);
else if (cmd === "state") result = await call("GET", "/__proof/state");
else if (cmd === "live-probe") {
  // Print the raw shape of the real API answers for the two missing routes.
  result = { note: "use curl against api.genlabs.dev with a test session" };
} else {
  console.error("unknown command");
  process.exit(2);
}
console.log(JSON.stringify(result, null, 2));
