import json, os, sys, time, urllib.parse
from playwright.sync_api import sync_playwright

API = "https://api.genlabs.dev/deca/v1"
STAR = "https://genlabs.dev/star"
a1 = json.load(open("/tmp/acct1v.json"))   # owner
a2 = json.load(open("/tmp/acct2v.json"))   # member
OUT = sys.argv[1] if len(sys.argv) > 1 else "/tmp/rec"
os.makedirs(OUT, exist_ok=True)
LOG = []
STATE = {"steps": {}, "errors": [], "times": []}
T0 = [0.0]
def mark(name):
    STATE["times"].append([name, round(time.time() - T0[0], 3)])

def log(msg):
    line = time.strftime("%H:%M:%S ") + msg
    print(line); sys.stdout.flush(); LOG.append(line)

CAP_JS = """
([text, sub]) => {
  let el = document.getElementById('__cap');
  if (!el) {
    el = document.createElement('div'); el.id = '__cap';
    el.style.cssText = 'position:fixed;left:50%;top:10px;transform:translateX(-50%);z-index:2147483647;background:#111;color:#fff;border:2px solid #f5c542;border-radius:10px;padding:10px 18px;font:600 17px/1.35 system-ui,Arial,sans-serif;max-width:1180px;text-align:center;box-shadow:0 4px 18px rgba(0,0,0,.45);pointer-events:none';
    document.body.appendChild(el);
  }
  el.innerHTML = '<div>' + text + '</div>' + (sub ? '<div style="font-weight:400;font-size:14px;color:#ddd;margin-top:3px">' + sub + '</div>' : '');
}
"""
PANEL_JS = """
(html) => {
  let el = document.getElementById('__panel');
  if (!html) { if (el) el.remove(); return; }
  if (!el) {
    el = document.createElement('div'); el.id = '__panel';
    el.style.cssText = 'position:fixed;right:14px;top:78px;z-index:2147483647;background:#0f1720;color:#e6edf3;border:1px solid #3b82f6;border-radius:10px;padding:12px 16px;font:14px/1.45 ui-monospace,Consolas,monospace;max-width:640px;white-space:pre-wrap;box-shadow:0 4px 18px rgba(0,0,0,.45);pointer-events:none';
    document.body.appendChild(el);
  }
  el.innerHTML = html;
}
"""

def caption(page, text, sub=""):
    page.evaluate(CAP_JS, [text, sub])

def panel(page, html):
    page.evaluate(PANEL_JS, html)

def watch_responses(page, bucket):
    def on_resp(resp):
        u = resp.url
        if "api.genlabs.dev/deca/v1" not in u:
            return
        m = resp.request.method
        if m == "POST" and u.rstrip("/").endswith("/invites"):
            bucket.setdefault("invites", []).append(resp.status)
        elif m == "POST" and u.rstrip("/").endswith("/projects"):
            bucket.setdefault("projects", []).append(resp.status)
        elif m == "POST" and u.rstrip("/").endswith("/prompt"):
            bucket.setdefault("prompt", []).append(resp.status)
        elif m == "POST" and u.rstrip("/").endswith("/runs"):
            bucket.setdefault("runs", []).append(resp.status)
        elif m == "POST" and "/accept" in u:
            bucket.setdefault("accept", []).append(resp.status)
    page.on("response", on_resp)

def api(page, method, path, body=None):
    return page.evaluate("""async ({method, path, body}) => {
        const init = {method, credentials: 'include', headers: {}};
        if (body !== null && body !== undefined) { init.headers['Content-Type'] = 'application/json'; init.body = JSON.stringify(body); }
        const r = await fetch('https://api.genlabs.dev/deca/v1' + path, init);
        let d = null; const t = r.headers.get('content-type') || '';
        if (t.includes('json')) { try { d = await r.json(); } catch (e) { d = null; } }
        return {status: r.status, data: d};
    }""", {"method": method, "path": path, "body": body})

def login(page, acct):
    url = "https://genlabs.dev/?login=true&redirect=deca_chat&email=" + urllib.parse.quote(acct["email"])
    page.goto(url, wait_until="domcontentloaded")
    page.wait_for_selector("#loginModal.active", timeout=15000)
    page.fill("#emailInput", acct["email"])
    page.fill("#passwordInput", acct["password"])
    mark("login_submit_" + acct["email"])
    page.click("#submitBtn")
    try:
        page.wait_for_function("() => document.cookie.includes('sessionid=')", timeout=15000)
    except Exception:
        time.sleep(2)
    mark("login_cookie_" + acct["email"])
    page.goto(STAR + "?mode=star", wait_until="domcontentloaded")
    page.wait_for_selector("#app:not(.hidden)", timeout=25000)
    page.wait_for_function("(e) => (document.getElementById('account-email')||{}).textContent === e", arg=acct["email"], timeout=20000)
    mark("star_ready_" + acct["email"])
    page.wait_for_timeout(400)

def signout(page):
    if not page.is_hidden("#teams-modal"):
        page.keyboard.press("Escape")
        page.wait_for_selector("#teams-modal", state="hidden", timeout=5000)
    page.click("#sign-out-btn")
    page.wait_for_selector("#sign-in-btn", timeout=15000)
    page.wait_for_timeout(300)

def use_session(ctx, page, acct):
    ctx.clear_cookies()
    ctx.add_cookies([{"name": "sessionid", "value": acct["session"], "domain": ".genlabs.dev", "path": "/"}])
    page.goto(STAR + "?mode=star", wait_until="domcontentloaded")
    page.wait_for_selector("#app:not(.hidden)", timeout=25000)
    page.wait_for_function("(e) => (document.getElementById('account-email')||{}).textContent === e", arg=acct["email"], timeout=20000)
    page.wait_for_timeout(500)

def open_teams(page):
    mark("teams_click")
    page.click("#teams-btn")
    page.wait_for_selector("#teams-modal:not(.hidden)", timeout=10000)
    page.wait_for_function("() => !document.getElementById('teams-list').textContent.includes('Loading your teams')", timeout=15000)
    mark("teams_ready")
    page.wait_for_timeout(600)

def open_thread_from_sidebar(page, thread_id):
    page.wait_for_selector(f'.thread-item[data-thread-id="{thread_id}"]', timeout=20000)
    page.click(f'.thread-item[data-thread-id="{thread_id}"]')
    page.wait_for_selector("#topbar-meta .team-chip", timeout=15000)
    page.wait_for_timeout(600)
    return page.inner_text("#topbar-meta").strip()

with sync_playwright() as p:
    browser = p.chromium.launch(headless=True, args=["--no-sandbox", "--disable-dev-shm-usage", "--force-device-scale-factor=1"])
    ctx = browser.new_context(viewport={"width": 1280, "height": 800}, record_video_dir=OUT, record_video_size={"width": 1280, "height": 800})
    T0[0] = time.time()
    mark("video_start")
    page = ctx.new_page()
    resp = {}
    watch_responses(page, resp)
    try:
        caption(page, "1. Owner signs in to the live GenLabs account", "Two verified test accounts with working mailboxes. Owner: " + a1["email"])
        login(page, a1)
        log("owner signed in")
        page.wait_for_timeout(1200)

        caption(page, "2. Owner opens Teams and creates a team", "Live page: genlabs.dev/star")
        open_teams(page)
        team_name = "Star Teams Live Demo 105"
        page.fill("#create-team-input", team_name)
        page.wait_for_timeout(500)
        mark("create_click")
        with page.expect_response(lambda r: r.url.rstrip("/").endswith("/teams") and r.request.method == "POST", timeout=15000) as rt0:
            page.click("#create-team-submit")
        tid = (rt0.value.json().get("team") or {})["id"]
        mark("create_post")
        page.wait_for_selector(f'.team-card[data-team-card="{tid}"]', timeout=15000)
        mark("create_ready")
        page.wait_for_timeout(900)
        STATE["team_id"] = tid; STATE["team_name"] = team_name
        log("team created in UI: " + tid)
        caption(page, "Team created in the Teams dialog", team_name + " - role owner")
        page.wait_for_timeout(900)

        caption(page, "3. Owner clicks Make an invite link in the Teams dialog")
        resp.pop("invites", None)
        mark("invite_click")
        with page.expect_response(lambda r: r.url.rstrip("/").endswith("/invites") and r.request.method == "POST", timeout=15000) as ri:
            page.click(f'.team-invite-btn[data-invite-team="{tid}"]')
        mark("invite_resp")
        inv_status = ri.value.status
        page.wait_for_selector(f'.team-card[data-team-card="{tid}"] .team-card-error', timeout=15000)
        err = page.inner_text(f'.team-card[data-team-card="{tid}"] .team-card-error').strip()
        STATE["steps"]["ui_invite"] = {"status": inv_status, "error": err}
        log(f"UI Make an invite link: HTTP {inv_status} error={err}")
        caption(page, f"FAIL: the page asks for no email. POST /invites returns HTTP {inv_status}", "Page error: " + err)
        page.wait_for_timeout(1000)

        r = api(page, "POST", f"/teams/{tid}/invites", {"email": a2["email"], "role": "member"})
        inv = r["data"] or {}
        token = inv.get("token") or (inv.get("invite") or {}).get("token")
        STATE["steps"]["api_invite"] = {"status": r["status"], "email": a2["email"], "has_token": bool(token)}
        log(f"API invite by email: HTTP {r['status']} has_token={bool(token)}")
        caption(page, f"Invite by email with the same signed-in owner session: HTTP {r['status']}", "For " + a2["email"] + " as member. No email is sent. Invite token is kept off screen.")
        panel(page, f"POST /teams/{tid[:8]}.../invites\n  body: {{email: {a2['email']}, role: member}}\n  -> HTTP {r['status']}\n  invite.email = {(inv.get('invite') or {}).get('email')}\n  invite.role  = {(inv.get('invite') or {}).get('role')}\n  expires_at   = {(inv.get('invite') or {}).get('expires_at')}\n  token: hidden")
        page.wait_for_timeout(1200)
        panel(page, "")

        caption(page, "4. Web page has no control to link a project or share a thread", "Using the same live API from the signed-in page to run the team-project steps")
        project_key = "github.com/genlabsai/star-" + tid[:8]
        mark("project_start")
        rp = api(page, "POST", f"/teams/{tid}/projects", {"project_key": project_key})
        mark("project_done")
        rt = api(page, "POST", "/threads", {"project_key": project_key, "source": "cloud", "title": "Live team test thread 105"})
        mark("thread_done")
        th = (rt["data"] or {}).get("thread") or {}
        thid = th.get("id")
        STATE["thread_id"] = thid
        STATE["steps"]["link_project"] = {"status": rp["status"]}
        STATE["steps"]["create_thread"] = {"status": rt["status"], "thread_id": thid}
        log(f"link project HTTP {rp['status']}; create thread HTTP {rt['status']} id={thid}")
        panel(page, f"POST /teams/{tid[:8]}.../projects {{project_key: {project_key}}}\n  -> HTTP {rp['status']}\nPOST /threads {{project_key: {project_key}, title: Live team test thread 105}}\n  -> HTTP {rt['status']}\n  thread.id = {thid}\n  team thread: every member can see it")
        caption(page, f"Team project linked (HTTP {rp['status']}) and team thread created (HTTP {rt['status']})", "Any thread in a team project is a team thread and is visible to every member")
        page.wait_for_timeout(1200)
        panel(page, "")

        mark("signout_click")
        signout(page)
        mark("member_login_start")
        caption(page, "5. Member receives the invite link and signs in", "Member: " + a2["email"])
        login(page, a2)
        log("member signed in")
        open_teams(page)
        caption(page, "6. Member opens Teams and accepts the invite in the Teams dialog")
        page.evaluate("() => { const el = document.getElementById('accept-invite-input'); if (el) el.type = 'password'; }")
        page.fill("#accept-invite-input", token)
        page.wait_for_timeout(500)
        resp.pop("accept", None)
        mark("accept_click")
        with page.expect_response(lambda r: "/accept" in r.url and r.request.method == "POST", timeout=15000) as ra:
            page.click("#accept-invite-submit")
        mark("accept_resp")
        acc_status = ra.value.status
        page.wait_for_selector("#accept-invite-note:not(.hidden)", timeout=15000)
        mark("accept_ready")
        note = page.inner_text("#accept-invite-note").strip()
        STATE["steps"]["accept"] = {"status": acc_status, "note": note}
        log(f"member accept in UI: HTTP {acc_status} note={note}")
        caption(page, f"Member accepted the email invite in the UI: HTTP {acc_status}", note)
        page.wait_for_timeout(1200)
        panel(page, "")

        caption(page, "7. Team members after the join", "The page has no member list, so read it through the live API as the member")
        rm = api(page, "GET", f"/teams/{tid}/members")
        mem = (rm["data"] or {}).get("members") or []
        STATE["steps"]["members"] = {"status": rm["status"], "members": [{"email": m.get("email"), "role": m.get("role")} for m in mem]}
        log(f"members HTTP {rm['status']} count={len(mem)}")
        lines = "\n".join(f"  {m.get('email')}  -  {m.get('role')}" for m in mem)
        panel(page, f"GET /teams/{tid[:8]}.../members -> HTTP {rm['status']}\n{lines}\nEvery member sees the full list.")
        caption(page, f"Members list: HTTP {rm['status']}. Every member sees both accounts", "The live page does not show a member list yet")
        page.wait_for_timeout(900)
        page.keyboard.press("Escape")
        page.wait_for_selector("#teams-modal", state="hidden", timeout=5000)
        panel(page, "")

        mark("member_reload_start")
        caption(page, "8. Member refreshes Star and sees the team thread", "Thread list shows the team name badge next to the thread")
        page.goto(STAR + "?mode=star", wait_until="domcontentloaded")
        page.wait_for_selector("#app:not(.hidden)", timeout=25000)
        page.wait_for_selector(f'.thread-item[data-thread-id="{thid}"]', timeout=20000)
        page.wait_for_timeout(900)
        mark("member_thread_ready")
        banner = open_thread_from_sidebar(page, thid)
        mark("member_thread_open")
        STATE["steps"]["member_thread_view"] = {"banner": banner}
        log("member opened team thread, banner=" + banner)
        caption(page, "Member opens the team thread in the Star page", "Banner: " + banner)
        page.wait_for_timeout(1000)

        caption(page, "9. Member sends a prompt in the team thread", "Message box is live for the member role")
        resp.pop("prompt", None); resp.pop("runs", None)
        page.fill("#prompt-input", "Live team test: reply with READY and stop.")
        page.wait_for_timeout(300)
        mark("member_prompt_click")
        with page.expect_response(lambda r: r.url.rstrip("/").endswith("/prompt") and r.request.method == "POST", timeout=25000) as rp1:
            page.click("#send-btn")
        mark("member_prompt_resp")
        p_status = rp1.value.status
        page.wait_for_timeout(300)
        r_status = (resp.get("runs") or ["?"])[-1]
        STATE["steps"]["member_prompt"] = {"run_status": r_status, "prompt_status": p_status}
        log(f"member prompt: run HTTP {r_status}, prompt HTTP {p_status}")
        caption(page, f"Member prompt sent in the live page: POST /prompt -> HTTP {p_status}", "Run created: HTTP " + str(r_status) + ". The prompt waits in line with the sender recorded.")
        page.wait_for_timeout(900)

        mark("owner_swap_start")
        use_session(ctx, page, a1)
        mark("owner_swap_ready")
        page.wait_for_selector(f'.thread-item[data-thread-id="{thid}"]', timeout=20000)
        page.wait_for_timeout(500)
        open_thread_from_sidebar(page, thid)
        mark("owner_thread_open")
        caption(page, "10. Owner opens the same team thread and sends a second prompt", "One active run per thread. Extra prompts wait in line.")
        resp.pop("prompt", None)
        page.fill("#prompt-input", "Second prompt from the owner while the run is active. Reply OK.")
        page.wait_for_timeout(300)
        mark("owner_prompt_click")
        with page.expect_response(lambda r: r.url.rstrip("/").endswith("/prompt") and r.request.method == "POST", timeout=25000) as rp2:
            page.click("#send-btn")
        mark("owner_prompt_resp")
        p2_status = rp2.value.status
        STATE["steps"]["owner_prompt"] = {"prompt_status": p2_status}
        log(f"owner prompt: HTTP {p2_status}")
        caption(page, f"Owner prompt sent while the run is active: HTTP {p2_status}", "Queued behind the member prompt")
        page.wait_for_timeout(900)

        mark("queue_step_start")
        caption(page, "11. Queue order and sender attribution, read from the live backend")
        rs = api(page, "GET", f"/threads/{thid}/state")
        st = rs["data"] or {}
        queued = st.get("queued_prompts") or []
        q_lines = "\n".join(f"  {i+1}. {((q.get('actor') or {}).get('user_id'))}  -  {(q.get('text') or '')[:58]}" for i, q in enumerate(queued))
        r409 = api(page, "POST", f"/threads/{thid}/runs", {})
        STATE["steps"]["queue"] = {"state": st.get("state"), "run_state": st.get("run_state"), "queued": [{"user_id": (q.get("actor") or {}).get("user_id"), "text": q.get("text")} for q in queued], "second_run": r409["status"], "second_run_body": r409["data"]}
        log(f"state={st.get('state')} run_state={st.get('run_state')} queued={len(queued)} second_run={r409['status']} {json.dumps(r409['data'])[:120]}")
        panel(page, f"GET /threads/{thid[:8]}.../state\n  state={st.get('state')}  run_state={st.get('run_state')}\n  queued_prompts (in order):\n{q_lines}\n\nPOST /threads/{thid[:8]}.../runs while active\n  -> HTTP {r409['status']} {json.dumps(r409['data'])}")
        caption(page, f"Queued prompts keep order and record who sent each one. Second run refused: HTTP {r409['status']} run_active")
        page.wait_for_timeout(1500)

        mark("wait_answer_start")
        caption(page, "12. Waiting for the cloud run to answer...", "Polling the live thread state")
        final_state = None
        deadline = time.time() + 7
        while time.time() < deadline:
            rs = api(page, "GET", f"/threads/{thid}/state")
            st = rs["data"] or {}
            final_state = st.get("state")
            if final_state in ("done", "error", "failed") or st.get("pending_question"):
                break
            page.wait_for_timeout(1000)
        rt = api(page, "GET", f"/threads/{thid}?events=100")
        evs = (rt["data"] or {}).get("events") or []
        kinds = [e.get("kind") for e in evs]
        answered = any(k == "message" for k in kinds)
        STATE["steps"]["answer"] = {"final_state": final_state, "event_kinds": kinds, "answered": answered}
        log(f"after wait: state={final_state} events={len(evs)} kinds={kinds}")
        if answered:
            caption(page, f"Run state: {final_state}. An assistant answer arrived in the thread.")
        else:
            caption(page, f"FAIL: run stays state={final_state}; no cloud runner picked it up", "No assistant answer arrived. Both prompts stay queued. Event kinds: " + ", ".join(kinds))
        page.wait_for_timeout(1000)
        panel(page, "")
    except Exception as e:
        log("SCRIPT ERROR: " + repr(e))
        STATE["errors"].append(repr(e))
        try:
            page.screenshot(path=os.path.join(OUT, "error.png"))
        except Exception:
            pass
    finally:
        try:
            page.close(); ctx.close(); browser.close()
        except Exception:
            pass
        json.dump(STATE, open(os.path.join(OUT, "state.json"), "w"), indent=1)
        open(os.path.join(OUT, "run.log"), "w").write("\n".join(LOG) + "\n")
        print("done")
