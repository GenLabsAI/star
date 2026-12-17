Drive a real browser: navigate, read the page, click, type, submit, upload, wait, and capture a screenshot. Use it to prove that a page actually works (a login flow, a form, a page you just built) instead of guessing from source or handing back a URL.

<usage>
- Actions: `navigate`, `snapshot`, `click`, `type`, `fill`, `press`, `select`, `scroll`, `upload`, `wait`, `screenshot`, `get`, `back`, `forward`, `reload`, `close`.
- The loop is snapshot → act → snapshot. `snapshot` returns the page as compact text where every interactive element has a ref (`@e1`, `@e2`); pass that ref as `ref` to `click`, `type`, `fill`, `select`, `upload`, or `wait`.
- Refs describe the page at snapshot time. After a navigation, or a DOM change such as a login redirect, take a new `snapshot` before using a ref again.
- `navigate` takes an absolute URL. A URL printed by the preview/hosting side is passed through unchanged. Inside the cloud machine a dev server on a port is reached at `http://127.0.0.1:<port>/`, because the browser runs on the same machine as the server.
- `type` appends to a field, `fill` clears it first. To submit, either `press` the `Enter` key or `click` the submit button; then `wait` for text or a URL that only the signed-in page shows.
- `screenshot` saves a PNG and returns the image; pass `full_page: true` for the whole document. The saved path is in the result, so you can reference the file in your reply.
- `get` reads a page fact (`url`, `title`, `text`, `value`); it is the cheapest way to confirm a redirect after submitting a form.
- `close` ends the session's browser. Sessions are isolated per Star session, so a browser you leave open is not shared with another session.
</usage>

<tips>
- Verify a login end to end: `navigate` the login page, `fill` the email and password refs, `click` submit, `wait` for a dashboard-only heading or `--url` pattern, then `screenshot` the signed-in page. Report the screenshot as the proof.
- A failed click says why (hidden, disabled, covered by another element such as a consent banner, or a stale ref); dismiss the covering element or take a fresh snapshot and retry instead of assuming the click worked.
- Prefer asserting on user-visible text over element counts: it is what proves the page rendered, not just returned 200.
- The browser is the machine's installed browser driven through `agent-browser`; if the tool reports that command is missing, that machine needs `npm install -g agent-browser && agent-browser install` (the cloud orb image ships it).
</tips>
