#!/usr/bin/env python3
"""Offline PTY smoke: native image ownership, fallback, resize and quit.
No account linking, WhatsApp traffic, desktop changes or external processes linger.
"""
import fcntl
import os
import pty
import re
import select
import signal
import struct
import subprocess
import sys
import tempfile
import termios
import time
from pathlib import Path

binary = str(Path(sys.argv[1] if len(sys.argv) > 1 else "bin/zarlchat").resolve())


def cleaned(data):
    data = re.sub(rb"\x1b_G.*?\x1b\\", b"", data, flags=re.S)
    data = re.sub(rb"\x1b\].*?(?:\x07|\x1b\\)", b"", data, flags=re.S)
    data = re.sub(rb"\x1b\[[0-?]*[ -/]*[@-~]", b"", data)
    return re.sub(rb"\s+", b"", data).lower()


def run(native, demo=True, photo_cell=None):
    master, slave = pty.openpty()
    child = None
    output, phase = bytearray(), bytearray()
    with tempfile.TemporaryDirectory(prefix="zarlchat-smoke-") as temp:
        profile = Path(temp) / "unopened"

        def read_once(timeout=0.05):
            if select.select([master], [], [], timeout)[0]:
                try:
                    chunk = os.read(master, 65536)
                except OSError:
                    return
                output.extend(chunk)
                phase.extend(chunk)
                if b"\x1b[6n" in chunk:
                    os.write(master, b"\x1b[1;1R")

        def wait(value, raw=False, timeout=6):
            deadline = time.monotonic() + timeout
            while time.monotonic() < deadline:
                read_once()
                if value in (phase if raw else cleaned(bytes(phase))):
                    return
                if child.poll() is not None:
                    raise AssertionError(f"exited {child.returncode}: {cleaned(bytes(phase))[-600:]!r}")
            raise AssertionError(f"missing {value!r}: {cleaned(bytes(phase))[-600:]!r}")

        def settle(duration=0.4):
            deadline = time.monotonic() + duration
            while time.monotonic() < deadline:
                read_once()

        def send(data):
            phase.clear()
            os.write(master, data)

        try:
            fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", 32, 110, 1100, 640))
            env = dict(os.environ, TERM="xterm-ghostty", TERM_PROGRAM="ghostty")
            args = [binary, "--data-dir", str(profile)]
            if demo:
                args.append("--demo")
            if not native:
                args.append("--no-native-images")
            child = subprocess.Popen(args, stdin=slave, stdout=slave, stderr=slave, env=env)
            wait(b"conversations")
            if demo:
                wait(b"alex")
                wait("👍2".encode())
                wait(b"conversations[active]")
                settle(0.8)  # finish local full-photo and avatar preparation
                if native:
                    assert b"a=t" in output and b"a=p,i=" in output, "inline native media missing"
                    assert len(set(re.findall(rb"a=t[^;]*,i=(\d+)", bytes(output)))) >= 4, "chat/sender avatars not uploaded"
                for mode in (1002, 1006):
                    pattern = rb"\x1b\[\?(?:\d+;)*" + str(mode).encode() + rb"(?:;\d+)*h"
                    assert re.search(pattern, bytes(output)), f"mouse reporting mode {mode} missing"
                # SGR wheel-up over history while keyboard focus remains on chats.
                send(b"\x1b[<64;80;15M" * 12)
                wait(b"foundtheperfectspot")
                send(b"\x1b[<0;80;14M\x1b[<0;80;14m")  # click history text, no media activation
                wait(b"messages[active]")
                fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", 16, 110, 1100, 320))
                os.kill(child.pid, signal.SIGWINCH)
                settle()
                # Only two conversation cards fit; hover-scroll reveals the third,
                # without selecting it or moving focus away from history.
                send(b"\x1b[<65;2;4M" * 8)
                wait(b"weekendplans")
                send(b"\x1b[<0;8;7M\x1b[<0;8;7m")  # click the scrolled Weekend conversation
                wait(b"seeyousaturday")
                send(b"\x1b[<64;2;4M" * 8)
                settle()
                send(b"\x1b[<0;8;4M\x1b[<0;8;4m")  # click Alex; keyboard focus is now chats
                wait(b"bringyourcamera")
                fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", 32, 110, 1100, 640))
                os.kill(child.pid, signal.SIGWINCH)
                settle()
                send(b"\tkk")  # timeline, select the photo
                settle()
                send(b"\r")  # Enter on photo opens composer, never media
                settle()
                assert b"640" not in cleaned(bytes(phase)), "Enter opened photo"
                send(b"\x1b")  # Escape returns to history
                settle()
                if native:
                    placements = re.findall(
                        rb"\x1b7\x1b\[(\d+);(\d+)H\x1b_Ga=p,i=\d+,p=1,x=\d+,y=\d+,w=\d+,h=\d+,c=(\d+),r=(\d+),",
                        bytes(output),
                    )
                    photos = [p for p in placements if int(p[2]) > 4]
                    assert photos, "inline photo placement missing"
                    row, col, _, _ = photos[-1]
                    photo_cell = (col, row)
                # Both modes have identical layout and inputs. Reuse the native
                # placement in fallback mode, sending exactly one click: probing
                # multiple rows would now open and immediately close the viewer.
                assert photo_cell is not None, "inline photo coordinates missing"
                col, row = photo_cell
                send(b"\x1b[<0;" + col + b";" + row + b"M\x1b[<0;" + col + b";" + row + b"m")
                if native:
                    wait(b"a=p,i=", raw=True)
                    assert b"d=A" not in output, "global image deletion"
                else:
                    wait("▀".encode(), raw=True)
                wait(b"640")
                send(b"f")
                settle()
                if native:
                    assert b"a=p,i=" in phase, "fullscreen did not place existing pixels"
                    assert b"a=t," not in phase and b"a=T" not in phase, "fullscreen retransmitted cached pixels"
                phase.clear()
                fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", 34, 120, 1200, 680))
                os.kill(child.pid, signal.SIGWINCH)
                if native:
                    wait(b"a=t,", raw=True)
                else:
                    settle()
                send(b"\x1b[<0;60;4M\x1b[<0;60;4m")  # close fullscreen, no click-through
                wait(b"thesamephoto,sharedagain")
                settle()
                assert b"640" not in cleaned(bytes(phase)), "close click reopened viewer"
                if native:
                    send(b"?")
                    settle()
                    assert b"a=d,d=I,i=" in phase, "overlay retained transcript pixels"
                    send(b"\x1b")
                    settle()
                send(b"\rsmoke-message\r")  # Enter enters composer; second Enter sends
                wait(b"smoke-message")
                settle()
                assert b"messagesubmitted" not in cleaned(bytes(phase)), "unwanted send-success message"
            else:
                send(b"c")
                wait(b"notencryptedatrest")
                send(b"\x1b")
                settle()
            assert not profile.exists(), "offline or disconnected mode touched profile"
            send(b"\x11")
            deadline = time.monotonic() + 6
            while child.poll() is None and time.monotonic() < deadline:
                read_once()
            assert child.wait(timeout=1) == 0, "unclean exit"
            settle(0.1)
            assert b"\x1b[?1049l" in output, "alternate screen not restored"
        finally:
            if child is not None and child.poll() is None:
                child.terminate()
                try:
                    child.wait(timeout=3)
                except subprocess.TimeoutExpired:
                    child.kill()
                    child.wait()
            os.close(master)
            os.close(slave)
    return photo_cell


photo_cell = run(True)
run(False, photo_cell=photo_cell)
run(False, demo=False)
print("PASS: clicks, reactions, pane focus, hover wheel, native images, fallback, resize, compose, disconnected consent and clean exit")
