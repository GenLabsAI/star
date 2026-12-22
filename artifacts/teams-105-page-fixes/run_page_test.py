import json, os, sys, time, urllib.parse
from playwright.sync_api import sync_playwright

API = "https://api.genlabs.dev/deca/v1"
STAR = "https://genlabs.dev/star"
WORK = "/workspace/chats/340ed850602bb606b4e27ff2"
SRC = os.environ.get("GENLABS_SRC", WORK + "/.genlabs-work")
OUT = WORK + "/artifacts/teams-105-page-fixes"
os.makedirs(OUT, exist_ok=True)
a1 = json.load(open("/tmp/acct1v.json"))   # owner
a2 = json.load(open("/tmp/acct2v.json"))   # member
TEAM = "073ff64e-5993-45d3-8ff0-d48b78d3982f"
PROJECT = "github.com/genlabsai/star-073ff64e"
INVITE_EMAIL = "page105check4@guerrillamailblock.com"
OTHER_PROJECT = "github.com/genlabsai/star-742b8d58"
RESULTS = {}
LOG = []

def log(msg):
    line = time.strftime("%H:%M:%S ") + msg
    print(line, flush=True)
    LOG.append(line)

def route_local(ctx):
    star_html = open(SRC + "/star.html", "rb").read()
    star_js = open(SRC + "/js/star.js", "rb").read()
    star_css = open(SRC + "/styles/star.css", "rb").read()
    def handler(route, request):
        u = request.url.split("?")[0]
        if u == "https://genlabs.dev/star" and request.resource_type == "document":
            route.fulfill(status=200, content_type="text/html; charset=utf-8", body=star_html)
        elif u == "https://genlabs.dev/js/star.js":
            route.fulfill(status=200, content_type="application/javascript; charset=utf-8", body=star_js)
        elif u == "https://genlabs.dev/styles/star.css":
            route.fulfill(status=200, content_type="text/css; charset=utf-8", body=star_css)
        elif u.startswith("https://genlabs.dev/fonts/"):
            fp = SRC + "/fonts/" + u.split("/fonts/")[1]
            if os.path.isfile(fp):
                route.fulfill(status=200, content_type="font/woff2" if fp.endswith("woff2") else "font/ttf", body=open(fp, "rb").read())
            else:
                route.abort()
        else:
            route.continue_()
    ctx.route("**/*", handler)

def login(page, acct, ctx):
    ctx.add_cookies([{"name": "sessionid", "value": acct["session"], "domain": ".genlabs.dev", "path": "/"}])
    page.goto(STAR + "?mode=star", wait_until="domcontentloaded")
    page.wait_for_selector("#app:not(.hidden)", timeout=25000)
    page.wait_for_function("(e) => (document.getElementById('account-email')||{}).textContent === e", arg=acct["email"], timeout=20000)
    page.wait_for_timeout(1200)

def shot(page, name):
    path = os.path.join(OUT, name)
    page.screenshot(path=path)
    log("shot " + name)

def open_teams(page):
    page.click("#teams-btn")
    page.wait_for_selector("#teams-modal:not(.hidden)", timeout=8000)
    page.wait_for_selector(f'[data-team-card="{TEAM}"] .team-members', timeout=40000)
    page.wait_for_timeout(500)

def card(page):
    return page.locator(f'[data-team-card="{TEAM}"]')

with sync_playwright() as p:
    browser = p.chromium.launch(headless=True, args=["--no-sandbox", "--disable-dev-shm-usage", "--force-device-scale-factor=1"])
    ctx1 = browser.new_context(viewport={"width": 1280, "height": 900})
    route_local(ctx1)
    p1 = ctx1.new_page()
    logs1 = []
    p1.on("console", lambda m: logs1.append(m.type + ": " + m.text) if m.type == "error" else None)
    login(p1, a1, ctx1)
    log("owner signed in on live server with local page files")

    # ---- 2. Teams dialog: members, projects, threads, invite email field
    open_teams(p1)
    c = card(p1)
    members_txt = c.locator(".team-members").inner_text()
    RESULTS["members_shown"] = {"owner": a1["email"] in members_txt, "member": a2["email"] in members_txt, "text": members_txt.replace("\n", " | ")}
    log("members in dialog: " + RESULTS["members_shown"]["text"])
    shot(p1, "01-teams-dialog-owner.png")

    # ---- 1. Invite validation and invite by email through the page
    c.locator("[data-invite-team]").click()
    p1.wait_for_selector(f'[data-team-card="{TEAM}"] .team-card-invite .team-card-error', timeout=5000)
    RESULTS["invite_empty_error"] = c.locator(".team-card-invite .team-card-error").inner_text().strip()
    log("invite empty -> page error: " + RESULTS["invite_empty_error"])
    c.locator("[data-invite-email]").fill("not-an-email")
    c.locator("[data-invite-email]").press("Enter")
    p1.wait_for_timeout(300)
    RESULTS["invite_invalid_error"] = c.locator(".team-card-invite .team-card-error").inner_text().strip()
    log("invite invalid -> page error: " + RESULTS["invite_invalid_error"])
    c.locator("[data-invite-email]").fill(INVITE_EMAIL)
    with p1.expect_response(lambda r: r.url.rstrip("/").endswith("/invites") and r.request.method == "POST", timeout=15000) as ri:
        c.locator("[data-invite-team]").click()
    inv_resp = ri.value
    req_body = json.loads(inv_resp.request.post_data or "{}")
    RESULTS["invite_post"] = {"status": inv_resp.status, "email_sent": req_body.get("email"), "role": req_body.get("role")}
    p1.wait_for_selector(f'[data-team-card="{TEAM}"] .team-invite-result', timeout=8000)
    label = c.locator(".team-invite-label").inner_text().strip()
    RESULTS["invite_label"] = label
    log(f"invite POST status {inv_resp.status} body email={req_body.get('email')} -> label: {label}")
    shot(p1, "02-invite-for-email.png")

    # ---- 2b. Link project in the page (duplicate first, then a new key)
    c.locator("[data-project-input]").fill(OTHER_PROJECT)
    with p1.expect_response(lambda r: r.url.rstrip("/").endswith("/projects") and r.request.method == "POST", timeout=30000) as rpd:
        c.locator("[data-link-project]").click()
    dup_status = rpd.value.status
    p1.wait_for_selector(f'[data-team-card="{TEAM}"] .team-link-row + .team-card-error', timeout=15000)
    dup_err = card(p1).locator(".team-link-row + .team-card-error").inner_text().strip()
    RESULTS["link_project_duplicate"] = {"status": dup_status, "error": dup_err}
    log(f"link duplicate project POST {dup_status} -> page error: {dup_err}")
    new_key = "github.com/genlabsai/star-page105c"
    c.locator("[data-project-input]").fill(new_key)
    with p1.expect_response(lambda r: r.url.rstrip("/").endswith("/projects") and r.request.method == "POST", timeout=30000) as rp:
        c.locator("[data-link-project]").click()
    proj_resp = rp.value
    RESULTS["link_project"] = {"status": proj_resp.status, "project_key": json.loads(proj_resp.request.post_data or "{}").get("project_key")}
    p1.wait_for_function("() => Array.from(document.querySelectorAll('.team-project')).some(e => e.textContent.includes('star-page105c'))", timeout=30000)
    chips = card(p1).locator(".team-project").all_inner_texts()
    RESULTS["link_project"]["chips"] = chips
    log(f"link project POST {proj_resp.status}; chips now: {chips}")
    shot(p1, "03-project-linked.png")
    p1.keyboard.press("Escape")
    p1.wait_for_selector("#teams-modal", state="hidden", timeout=4000)

    # ---- 4. Create a private thread from the page with the visibility choice
    p1.click("#new-thread-btn")
    p1.wait_for_selector("#empty-state:not(.hidden)", timeout=8000)
    p1.fill("#workspace-input", PROJECT)
    p1.wait_for_selector("#visibility-field:not(.hidden)", timeout=5000)
    vis_txt = p1.locator("#visibility-field").inner_text()
    RESULTS["visibility_choice_visible"] = "Only me" in vis_txt and "Everyone on" in vis_txt and "Star Teams Live Demo 105" in vis_txt
    log("visibility choice shown: " + str(RESULTS["visibility_choice_visible"]).lower())
    shot(p1, "04-visibility-choice.png")
    p1.check('input[name="thread-visibility"][value="private"]')
    p1.fill("#prompt-input", "Page test 105: private thread prompt from the owner.")
    p1.wait_for_timeout(300)
    with p1.expect_response(lambda r: r.url.rstrip("/").endswith("/deca/v1/threads") and r.request.method == "POST", timeout=20000) as rt:
        p1.click("#send-btn")
    th_resp = rt.value
    th_body = json.loads(th_resp.request.post_data or "{}")
    th_data = th_resp.json()
    priv_id = (th_data.get("thread") or {}).get("id")
    RESULTS["create_private"] = {"status": th_resp.status, "request_visibility": th_body.get("visibility"), "thread_visibility": (th_data.get("thread") or {}).get("visibility"), "id_prefix": (priv_id or "")[:8]}
    log(f"create private thread POST {th_resp.status} sent visibility={th_body.get('visibility')} got={RESULTS['create_private']['thread_visibility']}")
    p1.wait_for_selector(".queued-box", timeout=60000)
    p1.wait_for_timeout(600)
    banner = p1.locator("#team-banner").inner_text().strip()
    RESULTS["private_banner"] = banner.replace("\n", " | ")
    queued_txt = p1.locator(".queued-box").inner_text().strip()
    RESULTS["owner_single_queued"] = queued_txt.replace("\n", " | ")
    log("private thread banner: " + RESULTS["private_banner"])
    log("owner queued box: " + RESULTS["owner_single_queued"])
    shot(p1, "05-private-thread-queued-owner.png")

    # ---- 3. Share the private thread with the team from the banner
    with p1.expect_response(lambda r: "/deca/v1/threads/" in r.url and r.request.method == "PATCH", timeout=15000) as rsh:
        p1.click("#team-share-btn")
    sh_resp = rsh.value
    RESULTS["share_private_to_public"] = {"status": sh_resp.status, "sent": json.loads(sh_resp.request.post_data or "{}")}
    p1.wait_for_function("() => document.querySelector('#team-banner') && document.querySelector('#team-banner').textContent.includes('Public to team')", timeout=30000)
    RESULTS["shared_banner"] = p1.locator("#team-banner").inner_text().strip().replace("\n", " | ")
    log(f"share PATCH {sh_resp.status} -> banner: {RESULTS['shared_banner']}")
    shot(p1, "06-private-thread-shared.png")

    # ---- Member context
    ctx2 = browser.new_context(viewport={"width": 1280, "height": 900})
    route_local(ctx2)
    p2 = ctx2.new_page()
    logs2 = []
    p2.on("console", lambda m: logs2.append(m.type + ": " + m.text) if m.type == "error" else None)
    login(p2, a2, ctx2)
    log("member signed in on live server with local page files")
    open_teams(p2)
    c2 = card(p2)
    m2_txt = c2.locator(".team-members").inner_text()
    RESULTS["member_sees_members"] = a1["email"] in m2_txt and a2["email"] in m2_txt
    RESULTS["member_no_link_control"] = c2.locator("[data-link-project]").count() == 0
    RESULTS["member_no_invite_control"] = c2.locator("[data-invite-team]").count() == 0
    log(f"member dialog: sees members={RESULTS['member_sees_members']} link control={not RESULTS['member_no_link_control']} invite control={not RESULTS['member_no_invite_control']}")
    shot(p2, "07-teams-dialog-member.png")

    # Member sees the shared (public) thread and the queued prompts with sender names
    p2.keyboard.press("Escape")
    p2.wait_for_selector("#teams-modal", state="hidden", timeout=4000)
    p2.goto(STAR + "?mode=star", wait_until="domcontentloaded")
    p2.wait_for_selector("#app:not(.hidden)", timeout=25000)
    p2.wait_for_selector(f'.thread-item[data-thread-id="{priv_id}"]', timeout=40000)
    p2.click(f'.thread-item[data-thread-id="{priv_id}"]')
    p2.wait_for_selector("#transcript .queued-box", timeout=40000)
    p2.wait_for_timeout(500)
    m_banner = p2.locator("#team-banner").inner_text().strip().replace("\n", " | ")
    m_q = p2.locator(".queued-box").inner_text().strip().replace("\n", " | ")
    RESULTS["member_public_banner"] = m_banner
    RESULTS["member_queued"] = m_q
    log("member sees shared thread. banner: " + m_banner)
    log("member queued box: " + m_q)

    # Member sends a prompt while the run is active; owner then sends one too
    p2.fill("#prompt-input", "Page test 105: prompt from the member while the run is active.")
    p2.wait_for_timeout(200)
    with p2.expect_response(lambda r: r.url.rstrip("/").endswith("/prompt") and r.request.method == "POST", timeout=20000) as rmp:
        p2.click("#send-btn")
    RESULTS["member_prompt_status"] = rmp.value.status
    log(f"member prompt HTTP {rmp.value.status}")
    p2.wait_for_timeout(700)

    p1.bring_to_front()
    p1.wait_for_timeout(300)
    p1.fill("#prompt-input", "Page test 105: second prompt from the owner while the run is active.")
    p1.wait_for_timeout(200)
    with p1.expect_response(lambda r: r.url.rstrip("/").endswith("/prompt") and r.request.method == "POST", timeout=20000) as rop:
        p1.click("#send-btn")
    RESULTS["owner_prompt_status"] = rop.value.status
    log(f"owner second prompt HTTP {rop.value.status}")
    p1.wait_for_function("() => document.querySelectorAll('.queued-item').length >= 3", timeout=45000)
    p1.wait_for_timeout(500)
    q1 = p1.locator(".queued-box").inner_text().strip().replace("\n", " | ")
    RESULTS["owner_two_senders_queued"] = q1
    log("owner queued box with both senders: " + q1)
    shot(p1, "08-queued-prompts-two-senders-owner.png")
    p2.bring_to_front()
    try:
        p2.wait_for_function("() => document.querySelectorAll('.queued-item').length >= 3", timeout=40000)
    except Exception:
        log("member page did not show 3 queued items in time")
    p2.wait_for_timeout(500)
    q2 = p2.locator(".queued-box").inner_text().strip().replace("\n", " | ")
    RESULTS["member_two_senders_queued"] = q2
    log("member queued box with both senders: " + q2)
    shot(p2, "09-queued-prompts-two-senders-member.png")

    # ---- Private thread visibility rule: owner makes it private again; member loses it
    p1.bring_to_front()
    with p1.expect_response(lambda r: "/deca/v1/threads/" in r.url and r.request.method == "PATCH", timeout=15000) as rpr:
        p1.click("#team-share-btn")
    RESULTS["make_private_status"] = rpr.value.status
    p1.wait_for_function("() => document.querySelector('#team-banner') && document.querySelector('#team-banner').textContent.includes('Private to me')", timeout=30000)
    log(f"make private PATCH {rpr.value.status}; banner: {p1.locator('#team-banner').inner_text().strip()}")
    p2.reload(wait_until="domcontentloaded")
    p2.wait_for_selector("#app:not(.hidden)", timeout=25000)
    p2.wait_for_timeout(1500)
    priv_in_list = p2.locator(f'.thread-item[data-thread-id="{priv_id}"]').count()
    RESULTS["member_private_thread_in_list"] = priv_in_list
    # member tries to open the private thread directly
    open_res = p2.evaluate("""async (id) => {
        const r = await fetch('https://api.genlabs.dev/deca/v1/threads/' + encodeURIComponent(id), {credentials:'include'});
        return r.status;
    }""", priv_id)
    RESULTS["member_direct_read_private"] = open_res
    log(f"after make private: member list count={priv_in_list}, direct GET private thread HTTP {open_res}")
    p2.click("#teams-btn")
    p2.wait_for_selector("#teams-modal:not(.hidden)", timeout=8000)
    p2.wait_for_selector(f'[data-team-card="{TEAM}"] .team-members', timeout=30000)
    p2.wait_for_timeout(1200)
    rows = card(p2).locator(".team-thread-row").all_inner_texts()
    RESULTS["member_dialog_after_private"] = [r.replace("\n", " | ") for r in rows]
    log("member dialog thread rows after make private: " + str(RESULTS["member_dialog_after_private"]))
    shot(p2, "10-member-dialog-private-hidden.png")

    RESULTS["console_errors_owner"] = logs1[:5]
    RESULTS["console_errors_member"] = logs2[:5]
    browser.close()

open(OUT + "/page-test-results.json", "w").write(json.dumps(RESULTS, indent=1))
open(OUT + "/page-test.log", "w").write("\n".join(LOG) + "\n")
print("RESULTS_JSON " + json.dumps({k: v for k, v in RESULTS.items() if k not in ("owner_two_senders_queued", "member_two_senders_queued")}))
