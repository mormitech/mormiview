#!/usr/bin/env python3
"""Runs a real update on macOS or Linux and checks the result (Windows: test_windows_update.ps1).

  test_update.py PROGRAM NEW_PROGRAM PACKAGES VERSION [--limited]

PROGRAM is the program file of an old copy built with the tag updatetest, NEW_PROGRAM the one that has to be in its place afterwards,
PACKAGES the folder with the packages of VERSION. The app is started with its weekly reminder due and answers its questions from the
queue of control mode. A second window is open meanwhile: it has to stay. The window that updates has to close, and the new version has to run.
"""
import hashlib, json, os, signal, subprocess, sys, tempfile, time, urllib.request

prog, new, packages, version = sys.argv[1:5]
prog = os.path.realpath(prog)
sha = lambda p: hashlib.sha256(open(p, "rb").read()).hexdigest() if os.path.exists(p) else "none"
want = sha(new)
assert sha(prog) != want, "the old copy is the new version already"
home = tempfile.mkdtemp()
conf = os.path.join(home, "Library/Application Support" if sys.platform == "darwin" else ".config", "mormiview")
os.makedirs(conf)
ctl = os.path.join(home, "control.json")
port = 8765
env = {**os.environ, "HOME": home, "XDG_CONFIG_HOME": os.path.join(home, ".config"), "MORMIVIEW_UPDATE_SERVER": f"http://127.0.0.1:{port}",
       "MORMIVIEW_CONTROL_FILE": ctl}
server = subprocess.Popen([sys.executable, os.path.join(os.path.dirname(os.path.abspath(__file__)), "update_test_server.py"), packages, version, str(port)] + sys.argv[5:])


def running():
    out = subprocess.run(["ps", "-axo", "pid=,args="], capture_output=True, text=True).stdout
    return {int(l.split(None, 1)[0]) for l in out.splitlines() if len(l.split(None, 1)) == 2 and l.split(None, 1)[1].startswith(prog)}


before, started, problems = running(), [], []
try:
    other = subprocess.Popen([prog], env=env)
    started.append(other)
    time.sleep(3)
    open(os.path.join(conf, "update.json"), "w").write('{"remind":true,"asked":0}')
    app = subprocess.Popen([prog, "--control", "0"], env=env)
    started.append(app)
    for _ in range(400):
        if os.path.exists(ctl) and os.path.getsize(ctl):
            break
        time.sleep(0.02)
    c = json.load(open(ctl))

    def cmd(**m):
        r = urllib.request.Request(c["url"] + "/cmd", json.dumps(m).encode(), {"Authorization": "Bearer " + c["token"], "Content-Type": "application/json"})
        return json.load(urllib.request.urlopen(r, timeout=5))

    cmd(cmd="answer", kind="update", values=["Check now", "Install and restart"])
    asked, t0 = [], time.time()
    while time.time() - t0 < 60 and app.poll() is None:
        try:
            asked += cmd(cmd="dialogs").get("asked") or []
        except OSError:
            pass
        time.sleep(0.1)
    print("asked:", *asked, sep="\n  ")
    if app.poll() is None:
        problems.append("the old window did not close")
    fresh = set()
    for _ in range(100):
        fresh = running() - before - {app.pid, other.pid}
        if fresh:
            break
        time.sleep(0.1)
    time.sleep(3)
    if not fresh & running():
        problems.append("the new version does not run")
    if sha(prog) != want:
        problems.append("the new version is not in place")
    if other.poll() is not None:
        problems.append("the other window was closed by the update")
    if any("page" in q for q in asked):
        problems.append("a web page was offered")
    folder = os.path.dirname(prog if sys.platform != "darwin" else prog.split(".app/")[0])
    left = [n for n in os.listdir(folder) if n.startswith((".mormiview-update-", "mormiview-old"))]
    if left:
        problems.append(f"left behind: {left}")
finally:
    for p in started:
        if p.poll() is None:
            p.kill()
    for pid in running() - before:
        os.kill(pid, signal.SIGKILL)
    server.kill()
if problems:
    sys.exit("PROBLEMS:\n  " + "\n  ".join(problems))
print("OK: updated to", version, "and running; the other window stayed open")
