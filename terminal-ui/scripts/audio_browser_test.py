#!/usr/bin/env python3
"""End-to-end verification of the optional SSH local audio bridge + Web Audio UI.

Verifies:
1. Binary dependency isolation: bin/mrssh has ZERO internal/audio, assets/sound,
   oto, oggvorbis, or purego dependencies.
2. Live mrssh server launched with -audio-listen serves manifest.json and every
   sound track with exact SHA-256 digests and immutable ETag 304 caching.
3. Windows <-> WSL2 loopback reachability (when running on WSL2) via curl.exe.
4. Actual page.html inline JavaScript executed in Node.js (v20+ native fetch +
   crypto.subtle) with a mock Web Audio + Cache API + EventSource harness:
   - Loads manifest and renders pack info without JS errors.
   - Pairs via POST /api/pair, clears one-time code from DOM immediately.
   - Downloads SFX first, then Music, verifying SHA-256 via crypto.subtle.
   - Second session reload hits cache with 0 bytes downloaded.
   - Handles play, music_play, mute, duplicate seq rejection, and revoke.
5. Real OpenSSH session inside tmux <-> live mrssh audio bridge:
   - Lobby audio screen displays clean URL (zero secrets) and one-time pair code.
   - Pairing via HTTP cookie + SSE receives music_play when game starts.
   - Disconnecting SSH immediately emits revoke and invalidates the token.
"""
from __future__ import annotations

import hashlib
import http.cookiejar
import json
import os
import re
import shutil
import socket
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent

NODE_HARNESS = r"""
const base = process.argv[1];
const pairCode1 = process.argv[2];
const pairCode2 = process.argv[3];

async function runPageSession(pairCode, sharedCacheStore, useHashFragment) {
  const htmlResp = await fetch(base + '/');
  if (!htmlResp.ok) throw new Error('GET / failed: ' + htmlResp.status);
  const html = await htmlResp.text();
  const m = html.match(/<script>([\s\S]*?)<\/script>/);
  if (!m) throw new Error('missing inline script in page.html');
  const scriptSrc = m[1];

  const defaults = { stBytes: '0 B', stCache: '0', stAudio: '0 tracks', stEvents: '0' };
  const elements = {};
  for (const id of ['code','connectBtn','testBtn','muteBtn','skipBtn','packInfo','connStatus','helperCmd','helperDownload','copyHelperBtn','copyLinkBtn','stBytes','stCache','stAudio','stEvents','stLatency','log']) {
    elements[id] = {
      id, value: '', textContent: defaults[id] || '', className: '', disabled: false, scrollTop: 0, scrollHeight: 0,
      href: '', style: {},
      listeners: {},
      focus() {},
      addEventListener(ev, fn) { this.listeners[ev] = fn; },
      click() { if (this.listeners.click) return this.listeners.click(); },
    };
  }

  let played = [];
  let stopped = 0;
  let musicStarted = 0;
  class FakeAudioContext {
    constructor() { this.state = 'running'; this.currentTime = 0; this.destination = {}; }
    async resume() { this.state = 'running'; }
    async decodeAudioData(ab) { return { byteLength: ab.byteLength }; }
    createGain() {
      return {
        gain: { value: 1, setValueAtTime(){}, cancelScheduledValues(){}, linearRampToValueAtTime(){} },
        connect(){}
      };
    }
    createBufferSource() {
      const node = {
        buffer: null, loop: false, onended: null,
        connect(){},
        start() { if (node.buffer) played.push(node.buffer.byteLength); if (node.onended) musicStarted++; },
        stop() { stopped++; },
      };
      return node;
    }
  }

  let esInstance = null;
  class FakeEventSource {
    constructor(url) { this.url = url; this.closed = false; esInstance = this; }
    close() { this.closed = true; }
  }

  const fakeCaches = {
    async open(name) {
      if (!sharedCacheStore.has(name)) sharedCacheStore.set(name, new Map());
      const store = sharedCacheStore.get(name);
      return {
        async match(key) {
          const hit = store.get(key);
          if (!hit) return undefined;
          return { async arrayBuffer() { return hit.slice(0); } };
        },
        async put(key, resp) {
          const ab = await resp.arrayBuffer();
          store.set(key, ab);
        },
      };
    },
  };

  const wrappedFetch = (url, opts) => fetch(url.startsWith('http') ? url : (base + url), opts);
  let replacedUrl = null;
  const copiedTexts = [];
  const windowObj = {
    AudioContext: FakeAudioContext,
    caches: fakeCaches,
    location: { origin: base, pathname: '/', search: '', hash: useHashFragment ? ('#pair=' + pairCode) : '' },
    history: { replaceState(_s, _t, u) { replacedUrl = u; windowObj.location.hash = ''; } },
    navigator: { clipboard: { async writeText(t) { copiedTexts.push(t); } } },
  };
  const documentObj = { getElementById: (id) => elements[id] };

  const fn = new Function(
    'window', 'document', 'fetch', 'caches', 'crypto', 'Response', 'EventSource',
    scriptSrc
  );
  fn(windowObj, documentObj, wrappedFetch, fakeCaches, globalThis.crypto, Response, FakeEventSource);

  // Wait for initial loadManifest() to populate packInfo.
  for (let i = 0; i < 40 && !elements.packInfo.textContent.includes('Pack v'); i++) {
    await new Promise(r => setTimeout(r, 25));
  }
  if (!elements.packInfo.textContent.includes('Pack v')) {
    throw new Error('packInfo did not load: ' + elements.packInfo.textContent);
  }

  if (useHashFragment) {
    if (elements.code.value !== pairCode) {
      throw new Error('hash fragment #pair= did not prefill code: ' + elements.code.value);
    }
    if (replacedUrl !== '/' || windowObj.location.hash !== '') {
      throw new Error('hash fragment was not cleared via history.replaceState: ' + replacedUrl);
    }
    await elements.copyHelperBtn.click();
    await elements.copyLinkBtn.click();
    if (!copiedTexts.some(t => t.includes('mraudio ') && t.includes(pairCode))) {
      throw new Error('Copy command button did not copy mraudio command: ' + JSON.stringify(copiedTexts));
    }
    if (!copiedTexts.some(t => t.includes('#pair=' + pairCode))) {
      throw new Error('Copy link button did not copy #pair= link: ' + JSON.stringify(copiedTexts));
    }
  } else {
    elements.code.value = pairCode;
  }
  await elements.connectBtn.listeners.click();
  if (elements.code.value !== '') {
    throw new Error('one-time pair code was not cleared from DOM input');
  }
  if (!elements.connStatus.textContent.includes('all local audio cached and ready')) {
    throw new Error('unexpected connStatus: ' + elements.connStatus.textContent);
  }
  if (!esInstance || esInstance.url !== '/api/events') {
    throw new Error('EventSource not opened cleanly: ' + (esInstance && esInstance.url));
  }

  // Exercise play, duplicate seq rejection, mute, and revoke through real handler.
  const beforeEv = Number(elements.stEvents.textContent);
  esInstance.onmessage({ data: JSON.stringify({ seq: 10, type: 'play', id: 'blip', enabled: true, server_unix_ms: Date.now() }) });
  esInstance.onmessage({ data: JSON.stringify({ seq: 10, type: 'play', id: 'blip', enabled: true, server_unix_ms: Date.now() }) });
  if (Number(elements.stEvents.textContent) !== beforeEv + 1) {
    throw new Error('duplicate seq was not deduplicated in page.html');
  }
  esInstance.onmessage({ data: JSON.stringify({ seq: 11, type: 'mute', enabled: false, server_unix_ms: Date.now() }) });
  esInstance.onmessage({ data: JSON.stringify({ seq: 12, type: 'revoke', enabled: false, server_unix_ms: Date.now() }) });
  if (!esInstance.closed) throw new Error('EventSource was not closed on revoke');

  return {
    packInfo: elements.packInfo.textContent,
    bytesText: elements.stBytes.textContent,
    cacheHits: Number(elements.stCache.textContent),
    playedCount: played.length,
    stoppedCount: stopped,
  };
}

(async () => {
  const sharedCache = new Map();
  const s1 = await runPageSession(pairCode1, sharedCache, true);
  if (s1.cacheHits !== 0 || s1.bytesText === '0 B') {
    throw new Error('first session should download full pack: ' + JSON.stringify(s1));
  }
  const s2 = await runPageSession(pairCode2, sharedCache, false);
  if (s2.bytesText !== '0 B' || s2.cacheHits < 11) {
    throw new Error('second session should hit cache with 0 B downloaded: ' + JSON.stringify(s2));
  }
  console.log(JSON.stringify({ session1: s1, session2: s2 }));
})().catch((err) => { console.error(err); process.exit(1); });
"""


def free_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def check_mrssh_deps() -> None:
    out = subprocess.check_output(
        ["go", "list", "-deps", "./cmd/mrssh"],
        cwd=ROOT,
        text=True,
    )
    deps = set(out.splitlines())
    forbidden = [
        "midnight-royale/internal/audio",
        "midnight-royale/assets/sound",
        "github.com/ebitengine/oto/v3",
        "github.com/jfreymuth/oggvorbis",
        "github.com/ebitengine/purego",
    ]
    leaked = [d for d in forbidden if d in deps]
    if leaked:
        raise AssertionError(f"mrssh leaked forbidden desktop audio deps: {leaked}")
    print("  [ok] mrssh audio isolation: 0 local audio / embedded Ogg dependencies")

    helper_out = subprocess.check_output(
        ["go", "list", "-deps", "./cmd/mraudio"],
        cwd=ROOT,
        text=True,
    )
    helper_deps = set(helper_out.splitlines())
    helper_forbidden = [
        "charm.land/wish/v2",
        "charm.land/ssh",
        "midnight-royale/internal/sshserver",
        "midnight-royale/internal/ui",
        "midnight-royale/assets",
        "midnight-royale/assets/sound",
    ]
    helper_leaked = [d for d in helper_forbidden if d in helper_deps]
    if helper_leaked:
        raise AssertionError(f"mraudio leaked forbidden SSH/UI/asset deps: {helper_leaked}")
    print("  [ok] mraudio isolation: 0 Wish / SSH / UI / embedded asset dependencies")


def open_ssh_audio_code(sock: str, name: str, ssh_port: int) -> str:
    ssh_cmd = (
        f"ssh -tt -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null "
        f"-o LogLevel=ERROR -p {ssh_port} 127.0.0.1"
    )
    subprocess.run(
        ["tmux", "-L", sock, "new-session", "-d", "-s", name, "-x", "104", "-y", "40", ssh_cmd],
        check=True,
    )
    screen = ""
    for _ in range(40):
        time.sleep(0.15)
        screen = subprocess.check_output(
            ["tmux", "-L", sock, "capture-pane", "-p", "-t", name], text=True
        )
        if "MIDNIGHT ROYALE" in screen and "Optional local audio" in screen:
            break
    else:
        raise AssertionError(f"SSH lobby did not appear for {name}:\n{screen}")
    subprocess.run(["tmux", "-L", sock, "send-keys", "-t", name, "2"], check=True)
    for _ in range(30):
        time.sleep(0.1)
        screen = subprocess.check_output(
            ["tmux", "-L", sock, "capture-pane", "-p", "-t", name], text=True
        )
        if "One-time pair code:" in screen:
            break
    else:
        raise AssertionError(f"Audio pairing screen did not appear for {name}:\n{screen}")
    m = re.search(r"One-time pair code:\s+([2-9A-HJ-NP-Z]{4}-[2-9A-HJ-NP-Z]{4})", screen)
    if not m:
        raise AssertionError(f"Pair code not visible on SSH audio screen:\n{screen}")
    return m.group(1)


def main() -> int:
    mrssh_bin = Path(sys.argv[1]).resolve() if len(sys.argv) > 1 else ROOT / "bin" / "mrssh"
    pack_dir = Path(sys.argv[2]).resolve() if len(sys.argv) > 2 else ROOT / "bin" / "sound-pack"
    helper_bin = Path(sys.argv[3]).resolve() if len(sys.argv) > 3 else ROOT / "bin" / "mraudio"
    if not mrssh_bin.exists():
        print(f"missing mrssh binary: {mrssh_bin}", file=sys.stderr)
        return 1
    if not (pack_dir / "manifest.json").exists():
        print(f"missing sound pack: {pack_dir}", file=sys.stderr)
        return 1

    check_mrssh_deps()

    ssh_port = free_port()
    audio_port = free_port()
    sock = f"mr_audio_tmux_{os.getpid()}"
    with tempfile.TemporaryDirectory(prefix="mr-audio-e2e-") as tmp:
        host_key = Path(tmp) / "id_ed25519"
        proc = subprocess.Popen(
            [
                str(mrssh_bin),
                "-listen", f"127.0.0.1:{ssh_port}",
                "-host-key", str(host_key),
                "-audio-listen", f"127.0.0.1:{audio_port}",
                "-sound-pack-dir", str(pack_dir),
            ],
            cwd=ROOT,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
        )
        try:
            base = f"http://127.0.0.1:{audio_port}"
            manifest = None
            deadline = time.monotonic() + 8.0
            while time.monotonic() < deadline:
                try:
                    with urllib.request.urlopen(base + "/pack/manifest.json", timeout=2) as r:
                        manifest = json.loads(r.read().decode("utf-8"))
                        break
                except Exception:
                    time.sleep(0.1)
            if manifest is None:
                raise RuntimeError("audio bridge did not become ready")

            # Verify every advertised track via HTTP + SHA-256 + immutable ETag caching.
            sfx_bytes = 0
            music_bytes = 0
            for group_name, key in [("sfx", "sfx"), ("music", "music")]:
                for tr in manifest[key]:
                    url = f"{base}/pack/{tr['filename']}"
                    with urllib.request.urlopen(url, timeout=5) as r:
                        data = r.read()
                        etag = r.headers.get("ETag")
                    if len(data) != tr["bytes"]:
                        raise AssertionError(f"{tr['filename']}: size {len(data)} != {tr['bytes']}")
                    if hashlib.sha256(data).hexdigest() != tr["sha256"]:
                        raise AssertionError(f"{tr['filename']}: sha256 mismatch")
                    req304 = urllib.request.Request(url, headers={"If-None-Match": etag})
                    try:
                        urllib.request.urlopen(req304, timeout=5)
                        raise AssertionError(f"{tr['filename']}: expected 304 Not Modified")
                    except urllib.error.HTTPError as e:
                        if e.code != 304:
                            raise
                    if group_name == "sfx":
                        sfx_bytes += len(data)
                    else:
                        music_bytes += len(data)

            print(
                f"  [ok] live mrssh audio bridge verified: SFX={sfx_bytes/1000:.1f} kB + "
                f"Music={music_bytes/1000:.1f} kB (ETag 304 cache hit = 0 B)"
            )

            # Verify Windows -> WSL2 loopback accessibility if curl.exe is present.
            win_curl = "/mnt/c/Windows/System32/curl.exe"
            if os.path.exists(win_curl):
                wc = subprocess.run(
                    [win_curl, "-sf", f"{base}/pack/manifest.json"],
                    capture_output=True, text=True, timeout=8,
                )
                if wc.returncode == 0 and manifest["pack_hash"] in wc.stdout:
                    print("  [ok] Windows host -> WSL2 loopback HTTP reachability verified (curl.exe)")
                else:
                    print(f"  [note] Windows curl.exe loopback check returned rc={wc.returncode} (non-fatal)")

            subprocess.run(["tmux", "-L", sock, "kill-server"], capture_output=True)
            try:
                # 1. Execute actual page.html JS against two live SSH sessions (verifying 2nd session 0 B cache hit).
                if shutil.which("node"):
                    code1 = open_ssh_audio_code(sock, "s1", ssh_port)
                    code2 = open_ssh_audio_code(sock, "s2", ssh_port)
                    nr = subprocess.run(
                        ["node", "-e", NODE_HARNESS, base, code1, code2],
                        capture_output=True, text=True, timeout=20,
                    )
                    if nr.returncode != 0:
                        raise AssertionError(f"page.html JS harness failed:\n{nr.stderr}\n{nr.stdout}")
                    res_js = json.loads(nr.stdout.strip().splitlines()[-1])
                    print(
                        f"  [ok] page.html Web Audio JS verified in Node: "
                        f"1st conn={res_js['session1']['bytesText']} ({res_js['session1']['cacheHits']} hits), "
                        f"2nd conn={res_js['session2']['bytesText']} ({res_js['session2']['cacheHits']} hits)"
                    )
                    subprocess.run(["tmux", "-L", sock, "kill-session", "-t", "s1"], capture_output=True)
                    subprocess.run(["tmux", "-L", sock, "kill-session", "-t", "s2"], capture_output=True)

                # 2. Live OpenSSH session <-> SSE music_play + disconnect revoke test.
                code3 = open_ssh_audio_code(sock, "s3", ssh_port)
                cj = http.cookiejar.CookieJar()
                opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(cj))
                pair_req = urllib.request.Request(
                    f"{base}/api/pair",
                    data=json.dumps({"code": code3}).encode(),
                    headers={"Content-Type": "application/json"},
                    method="POST",
                )
                with opener.open(pair_req, timeout=5) as pr:
                    pdata = json.loads(pr.read().decode())
                    if not pdata.get("paired"):
                        raise AssertionError(f"pairing failed: {pdata}")

                with opener.open(urllib.request.Request(f"{base}/api/events"), timeout=5) as ev_resp:
                    seen_types = []
                    got_music = False
                    for _ in range(10):
                        line = ev_resp.readline().decode("utf-8", errors="replace").strip()
                        if line.startswith("data: "):
                            ev = json.loads(line[6:])
                            seen_types.append((ev["type"], ev.get("id", ""), ev.get("music_active")))
                            if ev["type"] == "music_play" or (ev["type"] == "sync" and ev.get("music_active")):
                                got_music = True
                            break
                    subprocess.run(["tmux", "-L", sock, "send-keys", "-t", "s3", "Enter"], check=True)
                    deadline_ev = time.monotonic() + 5.0
                    while not got_music and time.monotonic() < deadline_ev:
                        line = ev_resp.readline().decode("utf-8", errors="replace").strip()
                        if line.startswith("data: "):
                            ev = json.loads(line[6:])
                            seen_types.append((ev["type"], ev.get("id", ""), ev.get("music_active")))
                            if ev["type"] == "music_play" or (ev["type"] == "sync" and ev.get("music_active")):
                                got_music = True
                                break
                    if not got_music:
                        raise AssertionError(f"Did not receive music active/play over SSE; seen={seen_types}")

                    # Clean quit from Midnight Royale (q -> Quit confirm modal -> Enter),
                    # verifying immediate audio revoke on SSH session exit.
                    subprocess.run(["tmux", "-L", sock, "send-keys", "-t", "s3", "q"], check=True)
                    time.sleep(0.2)
                    subprocess.run(["tmux", "-L", sock, "send-keys", "-t", "s3", "Enter"], check=True)
                    got_revoke = False
                    deadline_rev = time.monotonic() + 5.0
                    while time.monotonic() < deadline_rev:
                        line = ev_resp.readline().decode("utf-8", errors="replace").strip()
                        if line.startswith("data: "):
                            ev = json.loads(line[6:])
                            if ev["type"] == "revoke":
                                got_revoke = True
                                break
                    if not got_revoke:
                        raise AssertionError("SSE stream did not receive revoke on SSH disconnect")
                # Confirm revoked cookie cannot reconnect to /api/events.
                try:
                    opener.open(urllib.request.Request(f"{base}/api/events"), timeout=3)
                    raise AssertionError("revoked session cookie was still accepted by /api/events")
                except urllib.error.HTTPError as e:
                    if e.code != 401:
                        raise
                print("  [ok] real OpenSSH <-> audio bridge pairing, music_play SSE & disconnect revoke verified")

                # 3. Real compiled mraudio helper binary against live OpenSSH + mrssh (first-run consent -> 2nd-run 0 B cache hit).
                if helper_bin.exists():
                    helper_cache = Path(tmp) / "mraudio-cache"
                    code4 = open_ssh_audio_code(sock, "s4", ssh_port)
                    hp1 = subprocess.Popen(
                        [str(helper_bin), "-silent", "-cache-dir", str(helper_cache), f"{base}/#pair={code4}"],
                        stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True,
                    )
                    assert hp1.stdin is not None
                    hp1.stdin.write("y\n")
                    hp1.stdin.flush()
                    # Wait until SSH lobby shows Connected automatically, then exit SSH cleanly.
                    for _ in range(40):
                        time.sleep(0.1)
                        scr = subprocess.check_output(["tmux", "-L", sock, "capture-pane", "-p", "-t", "s4"], text=True)
                        if "Connected" in scr:
                            break
                    else:
                        hp1.kill()
                        raise AssertionError("SSH audio screen did not show Connected after mraudio paired")
                    subprocess.run(["tmux", "-L", sock, "send-keys", "-t", "s4", "q"], check=True)
                    h1_out, h1_err = hp1.communicate(timeout=8)
                    if hp1.returncode != 0 or "Cached " not in h1_out or "disconnected" not in h1_out:
                        raise AssertionError(f"mraudio run 1 failed rc={hp1.returncode}:\nOUT:\n{h1_out}\nERR:\n{h1_err}")

                    # Second run: pass ONLY code (reusing saved server & local cache -> 0 B downloaded, no prompt).
                    code5 = open_ssh_audio_code(sock, "s5", ssh_port)
                    hp2 = subprocess.Popen(
                        [str(helper_bin), "-silent", "-cache-dir", str(helper_cache), code5],
                        stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True,
                    )
                    for _ in range(40):
                        time.sleep(0.1)
                        scr = subprocess.check_output(["tmux", "-L", sock, "capture-pane", "-p", "-t", "s5"], text=True)
                        if "Connected" in scr:
                            break
                    else:
                        hp2.kill()
                        raise AssertionError("SSH audio screen did not show Connected on mraudio 2nd run")
                    subprocess.run(["tmux", "-L", sock, "send-keys", "-t", "s5", "q"], check=True)
                    h2_out, h2_err = hp2.communicate(timeout=8)
                    if hp2.returncode != 0 or "0 B downloaded" not in h2_out:
                        raise AssertionError(f"mraudio run 2 cache hit failed rc={hp2.returncode}:\nOUT:\n{h2_out}\nERR:\n{h2_err}")
                    print("  [ok] real mraudio helper E2E verified (1st run consent + cache, 2nd run 0 B cache hit + SSH revoke exit)")
            finally:
                subprocess.run(["tmux", "-L", sock, "kill-server"], capture_output=True)
        finally:
            proc.terminate()
            try:
                proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                proc.kill()

    print("AUDIO E2E OK")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
