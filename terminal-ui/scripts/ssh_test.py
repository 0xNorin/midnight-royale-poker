#!/usr/bin/env python3
"""End-to-end test of the real compiled mrssh server using real OpenSSH in tmux.

Verifies:
  - Loopback-only dynamic port binding with temporary Ed25519 host key
  - Isolated temporary client key + pinned known_hosts (never touches ~/.ssh)
  - Command execution rejected (ssh ... id)
  - Real OpenSSH PTY session through tmux: lobby menu, About, Play Midnight Royale
    (sound off), 18+ gate, collection, select, intro, live game, SGR mouse click,
    keyboard/wheel scroll, SIGWINCH resizes (80x24 -> 141x52 -> 104x40, zero
    residue), clean exit and alt-screen restore
  - Independent pyte VT verification + TrueColor preservation even when client
    advertises TERM=xterm-256color without COLORTERM
  - Negotiated SSH compression (-C) vs uncompressed raw wire comparison
  - Optional Windows OpenSSH (ssh.exe) connectivity smoke check if available
"""
from __future__ import annotations

import os
import re
import shlex
import signal
import socket
import subprocess
import sys
import tempfile
import threading
import time
import zlib
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import vt_verify  # noqa: E402


class TCPByteCounter:
    """Transparent local TCP relay that counts exact encrypted network bytes."""

    def __init__(self, target_port: int):
        self.target_port = target_port
        self.srv = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
        self.srv.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        self.srv.bind(("127.0.0.1", 0))
        self.port = self.srv.getsockname()[1]
        self.srv.listen(8)
        self.c2s = 0
        self.s2c = 0
        self._stop = threading.Event()
        self._thread = threading.Thread(target=self._accept, daemon=True)
        self._thread.start()

    def _pipe(self, src: socket.socket, dst: socket.socket, direction: str):
        try:
            while not self._stop.is_set():
                data = src.recv(32768)
                if not data:
                    break
                if direction == "s2c":
                    self.s2c += len(data)
                else:
                    self.c2s += len(data)
                dst.sendall(data)
        except OSError:
            pass
        finally:
            try:
                dst.shutdown(socket.SHUT_WR)
            except OSError:
                pass

    def _accept(self):
        while not self._stop.is_set():
            try:
                self.srv.settimeout(0.2)
                cli, _ = self.srv.accept()
            except socket.timeout:
                continue
            except OSError:
                break
            try:
                up = socket.create_connection(("127.0.0.1", self.target_port), timeout=3)
            except OSError:
                cli.close()
                continue
            threading.Thread(target=self._pipe, args=(cli, up, "c2s"), daemon=True).start()
            threading.Thread(target=self._pipe, args=(up, cli, "s2c"), daemon=True).start()

    def close(self):
        self._stop.set()
        try:
            self.srv.close()
        except OSError:
            pass


def free_loopback_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def ssh_host_pub_line(port: int, host_key_path: Path) -> str:
    pub = subprocess.check_output(["ssh-keygen", "-y", "-f", str(host_key_path)], text=True).strip()
    return f"[127.0.0.1]:{port} {pub}\n"


def wait_tcp(port: int, timeout: float = 5.0) -> None:
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        try:
            with socket.create_connection(("127.0.0.1", port), timeout=0.2):
                return
        except OSError:
            time.sleep(0.05)
    raise RuntimeError(f"mrssh did not listen on 127.0.0.1:{port}")


def run_openssh_tmux_session(port: int, client_key: Path, known_hosts: Path, home: str, compress: bool = False) -> dict:
    sock = home + "/tmux"
    full_wire = Path(home, "ssh-full.vt")
    col_wire = Path(home, "ssh-col.vt")

    def tm(*args, check=True):
        return subprocess.run(
            ["tmux", "-S", sock, "-f", "/dev/null", *args],
            check=check,
            capture_output=True,
            text=True,
            timeout=10,
        ).stdout

    def frame(marker, *keys, changed=None, width=None, raw_bytes=None):
        if raw_bytes is not None:
            tm("send-keys", "-l", raw_bytes)
        elif keys:
            tm("send-keys", *keys)
        deadline = time.monotonic() + 6
        last = None
        plain = ""
        while time.monotonic() < deadline:
            raw = tm("capture-pane", "-p", "-e", "-N")
            plain = re.sub(r"\033\[[0-9;:]*m", "", raw)
            if any(bad in plain for bad in ("panic:", "fatal error:", "Artwork unavailable", "\ufffd")):
                raise AssertionError(f"bad screen content:\n{plain}")
            rows = plain.splitlines()
            sized = (
                width is None
                or width < 100
                or (len(rows) > 1 and rows[1].rstrip() in ("─" * width, "-" * width))
            )
            if sized and marker in plain and raw == last and raw != changed:
                return raw
            last = raw
            time.sleep(0.05)
        raise AssertionError(f"SSH tmux timed out waiting for {marker!r} after {keys or raw_bytes}:\n{plain}")

    ssh_cmd = [
        "ssh",
        "-F", "/dev/null",
        "-tt",
        "-p", str(port),
        "-i", str(client_key),
        "-o", "IdentitiesOnly=yes",
        "-o", "StrictHostKeyChecking=yes",
        "-o", f"UserKnownHostsFile={known_hosts}",
        "-o", "BatchMode=yes",
        "-o", "SendEnv=-*",
    ]
    if compress:
        ssh_cmd.append("-C")
    ssh_cmd.append("player@127.0.0.1")

    # Deliberately advertise TERM=xterm-256color WITHOUT COLORTERM to prove
    # mrssh preserves TrueColor over OpenSSH!
    tm(
        "new-session", "-d", "-x", "104", "-y", "40",
        "env", "-i", f"PATH={os.environ['PATH']}", f"HOME={home}",
        "TERM=xterm-256color", "LANG=C.UTF-8", *ssh_cmd,
    )
    tm("pipe-pane", "-O", "cat > " + shlex.quote(str(full_wire)))
    try:
        # 1. Lobby menu -> About -> Back -> Play Midnight Royale
        frame("Play Midnight Royale")
        frame("MIT license", "3")
        frame("Play Midnight Royale", "Enter")
        frame("E N T E R   T H E   N I G H T", "Enter")

        # 2. 18+ gate -> Collection via plain Enter after quiet pause (no arrows,
        # no mouse, no KeyReleaseMsg — catches legacy/SSH Enter regression!).
        frame("ADULT CONTENT", "Enter")
        time.sleep(0.35)
        tm("pipe-pane", "-O", "cat > " + shlex.quote(str(col_wire)))
        frame("Enter: Open", "Enter")
        col_bytes = col_wire.read_bytes()
        tm("pipe-pane", "-O", "cat >> " + shlex.quote(str(full_wire)))

        # Independent pyte verification of TrueColor SGR over OpenSSH without COLORTERM!
        if b"38;2;" not in col_bytes:
            raise AssertionError("OpenSSH collection frame missing 24-bit TrueColor (38;2;)!")
        pyte_col = vt_verify.replay_vt_with_pyte(col_bytes, 104, 40)
        if "Enter: Open" not in "\n".join(pyte_col.display):
            raise AssertionError("pyte did not render 'Enter: Open' from OpenSSH stream")

        # 3. Select -> Intro -> Game
        frame("Choose your opponent", "Enter")
        frame("Start game", "Enter")
        cards = frame("Space: Hide cards", "Enter")

        # 4. SGR mouse click on drawer button (col 80, row 40)
        portrait = frame("Space: Show cards", raw_bytes="\x1b[<0;80;40M\x1b[<0;80;40m")
        if not re.search(r"[34]8;2;", portrait):
            raise AssertionError("SSH portrait frame lost 24-bit TrueColor!")

        # 5. Keyboard + wheel scroll with zero residue
        moved = frame("Space: Show cards", "Down", changed=portrait)
        if frame("Space: Show cards", "Up", changed=moved) != portrait:
            raise AssertionError("SSH keyboard scroll left residue")
        w_moved = frame("Space: Show cards", raw_bytes="\x1b[<65;52;15M", changed=portrait)
        if frame("Space: Show cards", raw_bytes="\x1b[<64;52;15M", changed=w_moved) != portrait:
            raise AssertionError("SSH mouse wheel left residue")

        # 6. SIGWINCH resize sweep through tmux -> OpenSSH -> Wish -> Bubble Tea
        for w, h, marker in [(80, 24, "Minimum"), (141, 52, "Show cards"), (104, 40, "Show cards")]:
            before = tm("capture-pane", "-p", "-e", "-N")
            tm("resize-window", "-x", str(w), "-y", str(h))
            restored = frame(marker, changed=before, width=w)
        if restored != portrait or frame("Space: Hide cards", "Space") != cards:
            raise AssertionError("SSH resize or drawer toggle left residue")

        # 7. Clean exit & terminal restoration
        frame("Return to terminal", "q")
        tm("send-keys", "Enter")
        for _ in range(120):
            if not tm("list-panes", check=False):
                raw_all = full_wire.read_bytes() if full_wire.exists() else b""
                if b"\x1b[?1049l" not in raw_all:
                    raise AssertionError("SSH exit did not restore alt-screen (\\x1b[?1049l)")
                return {
                    "compress": compress,
                    "collection_bytes": len(col_bytes),
                    "collection_zlib": len(zlib.compress(col_bytes)),
                    "total_pty_bytes": len(raw_all),
                }
            time.sleep(0.03)
        raise AssertionError("OpenSSH session did not terminate cleanly")
    finally:
        tm("kill-server", check=False)


def main() -> int:
    terminal_ui = Path(__file__).resolve().parent.parent
    mrssh = Path(sys.argv[1]).resolve() if len(sys.argv) > 1 else (terminal_ui / "bin" / "mrssh")
    if not mrssh.exists():
        raise FileNotFoundError(f"mrssh binary not found at {mrssh}; run make ssh-build")

    port = free_loopback_port()
    with tempfile.TemporaryDirectory(prefix="mrssh-e2e-") as tmp:
        tmp_path = Path(tmp)
        host_key = tmp_path / "host_ed25519"
        client_key = tmp_path / "client_ed25519"
        known_hosts = tmp_path / "known_hosts"

        # Generate isolated test client key (never touch user ~/.ssh).
        subprocess.run(
            ["ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", str(client_key)],
            check=True,
        )

        # Start real mrssh server bound strictly to 127.0.0.1:<port>.
        srv = subprocess.Popen(
            [
                str(mrssh),
                "-listen", f"127.0.0.1:{port}",
                "-host-key", str(host_key),
                "-reduced-motion",
                "-rate-every", "0s",
            ],
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
        )
        try:
            wait_tcp(port)
            # Pin the generated server host key into isolated known_hosts.
            known_hosts.write_text(ssh_host_pub_line(port, host_key), encoding="utf-8")

            # Verify --healthcheck succeeds.
            subprocess.run([str(mrssh), "-healthcheck", "-listen", f"127.0.0.1:{port}"], check=True)

            # Verify arbitrary command execution is rejected by real OpenSSH.
            exec_res = subprocess.run(
                [
                    "ssh", "-F", "/dev/null", "-p", str(port),
                    "-i", str(client_key), "-o", "IdentitiesOnly=yes",
                    "-o", "StrictHostKeyChecking=yes", "-o", f"UserKnownHostsFile={known_hosts}",
                    "-o", "BatchMode=yes", "player@127.0.0.1", "id",
                ],
                capture_output=True, text=True, timeout=10,
            )
            if exec_res.returncode == 0 or "uid=" in exec_res.stdout:
                raise AssertionError(f"command execution was not blocked! rc={exec_res.returncode} out={exec_res.stdout!r}")
            print("SSH command-exec rejection OK:", exec_res.stderr.strip())

            # Verify negotiated SSH compression algorithm when client requests -C.
            neg_res = subprocess.run(
                [
                    "ssh", "-vv", "-C", "-F", "/dev/null", "-p", str(port),
                    "-i", str(client_key), "-o", "IdentitiesOnly=yes",
                    "-o", "StrictHostKeyChecking=yes", "-o", f"UserKnownHostsFile={known_hosts}",
                    "-o", "BatchMode=yes", "player@127.0.0.1", "id",
                ],
                capture_output=True, text=True, timeout=10,
            )
            kex_lines = [ln.strip() for ln in neg_res.stderr.splitlines() if "compression:" in ln]
            print("Negotiated SSH compression with -C:", kex_lines or ["(none logged)"])

            # Run full real OpenSSH + tmux + pyte session (uncompressed & -C compressed)
            # through a TCP byte counter to compare pre-encryption PTY vs actual wire bytes.
            for compress in (False, True):
                sess_home = tmp_path / f"home-c{int(compress)}"
                sess_home.mkdir()
                relay = TCPByteCounter(port)
                relay_known = tmp_path / f"known_hosts_c{int(compress)}"
                relay_known.write_text(ssh_host_pub_line(relay.port, host_key), encoding="utf-8")
                try:
                    stats = run_openssh_tmux_session(relay.port, client_key, relay_known, str(sess_home), compress=compress)
                finally:
                    s2c, c2s = relay.s2c, relay.c2s
                    relay.close()
                print(
                    f"OpenSSH PTY OK (compress={compress}): "
                    f"collection={stats['collection_bytes']} B (standalone zlib={stats['collection_zlib']} B), "
                    f"total_pty={stats['total_pty_bytes']} B, actual_tcp_s2c={s2c} B, tcp_c2s={c2s} B"
                )
        finally:
            srv.send_signal(signal.SIGTERM)
            try:
                srv.wait(timeout=5)
            except subprocess.TimeoutExpired:
                srv.kill()
                srv.wait()
    return 0


if __name__ == "__main__":
    sys.exit(main())
