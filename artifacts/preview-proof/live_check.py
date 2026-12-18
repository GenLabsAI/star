#!/usr/bin/env python3
"""Prove a real cloud turn publishes a preview link in the Star thread."""
from __future__ import annotations
import fcntl, json, os, pty, re, select, struct, sys, termios, time, urllib.request
import pyte
import pyte.screens as pyte_screens
_orig_sgr = pyte_screens.Screen.select_graphic_rendition
def _sgr(self, *args, private=False, **kwargs):
    return _orig_sgr(self, *args)
pyte_screens.Screen.select_graphic_rendition = _sgr

BASE = os.environ.get("DECA_AGENT_API_BASE_URL", "https://api.genlabs.dev")
MODEL = os.environ.get("CLOUD_PROOF_MODEL", "deca-2.6-mini")
MODEL_BASE = BASE + "/deca/v1"
HOME = os.path.abspath(os.environ.get("DRIVE_HOME", "/tmp/star-preview-home"))
PROMPT = os.environ.get("PREVIEW_PROOF_PROMPT",
    "On this cloud machine, do only this and do not read or edit any existing files. "
    "Write a file named index.html in the current folder with the text PREVIEW-OK-42 inside. "
    "Then start a background web server for this folder on port 4173 with this exact command: "
    "`nohup python3 -m http.server 4173 --bind 127.0.0.1 >/tmp/preview-server.log 2>&1 &`. "
    "Wait two seconds, check it is listening on port 4173, and reply with the word DONE. "
    "Do not start any other server.")

def enroll():
    signals = {"machine_id":"star-preview-proof","host_id":"star-preview-proof","hostname":"star-preview-proof","cpu":"star-preview-proof","os":"linux"}
    req = urllib.request.Request(BASE+"/deca/v1/opencode/enroll", data=json.dumps({"signals":signals}).encode(), method="POST")
    req.add_header("Content-Type","application/json"); req.add_header("User-Agent","star-preview-probe")
    with urllib.request.urlopen(req, timeout=60) as resp:
        return json.loads(resp.read())["api_key"]

def prepare(model_key):
    config_dir=os.path.join(HOME,".config","crush"); data_dir=os.path.join(HOME,".local","share","crush"); work_dir=os.path.join(HOME,"work")
    for d in (config_dir,data_dir,work_dir): os.makedirs(d,exist_ok=True)
    cfg={"options":{"disable_default_providers":True,"disable_notifications":True},
         "providers":{"deca":{"name":"Deca","type":"openai-compat","base_url":MODEL_BASE,"api_key":model_key,
             "models":[{"id":MODEL,"name":"Deca 2.6 Mini","context_window":200000}]}},
         "models":{"large":{"provider":"deca","model":MODEL},"small":{"provider":"deca","model":MODEL}}}
    with open(os.path.join(config_dir,"crush.json"),"w") as fh: json.dump(cfg,fh)
    if not os.path.isdir(os.path.join(work_dir,".git")):
        os.system("git -C %s init -q" % work_dir)
        os.system("git -C %s remote add origin https://github.com/GenLabsAI/star.git" % work_dir)
    return config_dir,data_dir,work_dir

class Session:
    def __init__(self,binary,config_dir,data_dir,work_dir,model_key):
        env={**os.environ,"HOME":HOME,"TERM":"xterm-256color","COLORTERM":"truecolor",
             "CRUSH_GLOBAL_CONFIG":config_dir,"CRUSH_GLOBAL_DATA":data_dir,
             "DECA_AGENT_API_BASE_URL":BASE,"DECA_SESSION_ID":os.environ.get("DECA_SESSION_ID",""),
             "DECA_MODEL":MODEL,"DECA_MODEL_BASE_URL":MODEL_BASE,"DECA_MODEL_API_KEY":model_key}
        if not env.get("DECA_API_KEY"):
            env.pop("DECA_SESSION_ID",None); env.pop("TEST_SESSION_ID",None)
        self.pid,self.fd=pty.fork()
        if self.pid==0:
            os.chdir(work_dir); os.execve(binary,[binary],env); os._exit(127)
        fcntl.ioctl(self.fd,termios.TIOCSWINSZ,struct.pack("HHHH",55,140,0,0))
        self.screen=pyte.Screen(140,55); self.stream=pyte.ByteStream(self.screen)
    def drain(self,seconds):
        end=time.time()+seconds
        while time.time()<end:
            r,_,_=select.select([self.fd],[],[],0.2)
            if not r: continue
            try: data=os.read(self.fd,65536)
            except OSError: return False
            if not data: return False
            self.stream.feed(data)
        return True
    def send(self,text,pause=1.0,per_char=0.03):
        for ch in text:
            os.write(self.fd,ch.encode()); time.sleep(per_char)
        self.drain(pause)
    def enter(self,pause=1.5):
        os.write(self.fd,b"\r"); self.drain(pause)
    def view(self): return "\n".join(self.screen.display).rstrip()
    def grid(self):
        return [[{"ch":self.screen.buffer[y][x].data or " ","fg":self.screen.buffer[y][x].fg,"bg":self.screen.buffer[y][x].bg} for x in range(self.screen.columns)] for y in range(self.screen.lines)]
    def kill(self):
        try: os.kill(self.pid,9)
        except ProcessLookupError: pass
        try: os.waitpid(self.pid,os.WNOHANG)
        except ChildProcessError: pass

def fetch(url):
    req=urllib.request.Request(url); req.add_header("User-Agent","star-preview-probe")
    try:
        with urllib.request.urlopen(req,timeout=30) as resp:
            return resp.status,resp.read().decode(errors="replace")
    except urllib.error.HTTPError as err:
        return err.code, err.read().decode(errors="replace")

def main():
    binary,out_dir=sys.argv[1],os.path.abspath(sys.argv[2]); os.makedirs(out_dir,exist_ok=True)
    started=time.time()
    log=open(os.path.join(out_dir,"preview-live.txt"),"w"); frames=[]; result={"ok":False}
    def note(line):
        log.write("t=%.1fs %s\n"%(time.time()-started,line)); log.flush(); print(line,flush=True)
    def frame(name,s):
        v=s.view(); log.write("\n=== screen: %s ===\n%s\n"%(name,v)); log.flush(); frames.append((name,v,s.grid()))
    model_key=enroll(); config_dir,data_dir,work_dir=prepare(model_key)
    s=Session(binary,config_dir,data_dir,work_dir,model_key)
    for _ in range(90):
        s.drain(1)
        if "Ready for instructions" in s.view() or "master" in s.view(): break
    note("star opened"); frame("1. star opened",s)
    # Turn cloud mode on through the real command.
    on=False
    for attempt in range(3):
        s.send("/cloud",1.2); s.enter(2.0); s.send("\x1b",1.2)
        if "CLOUD" in s.view() or "Cloud mode on" in s.view(): on=True; break
    if not on:
        note("cloud mode not confirmed"); frame("no cloud mode",s); s.kill(); log.close(); return 1
    note("cloud mode on"); frame("2. cloud mode on",s)
    s.send(PROMPT,0.5); s.enter(2.0); note("preview prompt submitted")
    url=None; deadline=time.time()+420
    while time.time()<deadline:
        s.drain(2)
        v=s.view()
        if "Preview is open on port 4173" in v:
            m=re.search(r"https://\S+",v)
            if m:
                url=m.group(0).rstrip(".,)")
                note("preview line appeared: %s"%url)
                break
        if "DONE" in v and "Preview is open" not in v:
            # keep waiting for the poll, the turn may finish before the next poll
            pass
    frame("3. preview link in the thread",s)
    if not url:
        note("no preview link appeared"); result["error"]="no link"; s.kill(); log.close()
        with open(os.path.join(out_dir,"preview-live.json"),"w") as fh: json.dump(result,fh,indent=2)
        return 1
    status,body=fetch(url)
    note("preview URL without credential: HTTP %d, %d bytes, has PREVIEW-OK-42: %s"%(status,len(body),"PREVIEW-OK-42" in body))
    result.update({"url":url,"status":status,"body_has_marker":"PREVIEW-OK-42" in body,"ok":status==200 and "PREVIEW-OK-42" in body})
    # Save a copy of the served page and grid, then close.
    with open(os.path.join(out_dir,"served-preview-live.html"),"w") as fh: fh.write(body)
    s.kill(); log.close()
    for i,(name,_,grid) in enumerate(frames):
        with open(os.path.join(out_dir,"preview-grid-%d.json"%i),"w") as fh: json.dump(grid,fh)
    with open(os.path.join(out_dir,"preview-live.json"),"w") as fh: json.dump(result,fh,indent=2)
    return 0 if result["ok"] else 1
if __name__=="__main__":
    sys.exit(main())
