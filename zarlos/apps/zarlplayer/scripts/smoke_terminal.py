#!/usr/bin/env python3
"""Offline end-to-end terminal smoke: no Spotify login, network, or audio."""
import fcntl, os, pty, re, select, signal, struct, subprocess, sys, tempfile, termios, time
from pathlib import Path

binary=str(Path(sys.argv[1] if len(sys.argv)>1 else "bin/zarlplayer").resolve())
def cleaned(data):
    data=re.sub(rb"\x1b_G.*?\x1b\\", b"", data, flags=re.S)
    data=re.sub(rb"\x1b\].*?(?:\x07|\x1b\\)", b"", data, flags=re.S)
    data=re.sub(rb"\x1b\[[0-?]*[ -/]*[@-~]", b"", data)
    return re.sub(rb"\s+", b"", data).lower()

def run(demo):
    master,slave=pty.openpty();child=None;output=bytearray();phase=bytearray()
    with tempfile.TemporaryDirectory(prefix="zarlplayer-pty-") as profile:
        def read_once(timeout=0.05):
            if select.select([master],[],[],timeout)[0]:
                chunk=os.read(master,65536);output.extend(chunk);phase.extend(chunk)
                if b"\x1b[6n" in chunk:os.write(master,b"\x1b[1;1R")
        def wait_for(words, timeout=6):
            until=time.monotonic()+timeout
            while time.monotonic()<until:
                read_once()
                text=cleaned(bytes(phase))
                if all(word in text for word in words):return
                if child.poll() is not None:raise AssertionError(f"child exited {child.returncode}: {text[-1500:]!r}")
            raise AssertionError(f"missing {words!r}: {cleaned(bytes(phase))[-1500:]!r}")
        def wait_lyrics_terminal(timeout=6):
            until=time.monotonic()+timeout
            terminal=(b"nolyricsavailable",b"lyricsunavailableonspotify",b"lyricsunavailable")
            while time.monotonic()<until:
                read_once()
                text=cleaned(bytes(phase))
                if any(label in text for label in terminal):return
                if child.poll() is not None:raise AssertionError(f"child exited {child.returncode}: {text[-1500:]!r}")
            raise AssertionError(f"lyrics never reached terminal state: status snippets {re.findall(rb'(?:loading|lyrics|unavailable|nothingplaying).{0,65}', cleaned(bytes(phase)))[-20:]!r}; tail {cleaned(bytes(phase))[-500:]!r}")
        def wait_bytes(value, timeout=6):
            until=time.monotonic()+timeout
            while time.monotonic()<until:
                read_once()
                if value in phase:return
                if child.poll() is not None:raise AssertionError(f"child exited {child.returncode}")
            raise AssertionError(f"missing native marker {value!r}")
        def settle(seconds=0.35):
            until=time.monotonic()+seconds
            while time.monotonic()<until:read_once()
        def send(value):phase.clear();os.write(master,value)
        try:
            fcntl.ioctl(slave,termios.TIOCSWINSZ,struct.pack("HHHH",30,100,1000,600))
            env=os.environ.copy();env.update(TERM="xterm-ghostty",TERM_PROGRAM="ghostty")
            args=[binary,"--no-mpris","--data-dir",profile]+(["--demo"] if demo else [])
            child=subprocess.Popen(args,stdin=slave,stdout=slave,stderr=slave,env=env)
            wait_for([b"playlists",b"artists",b"albums"])
            if demo:
                wait_for([b"nothingplaying"])
            else:
                # Connection is a persistent glyph; startup diagnostics may
                # legitimately take the message lane instead of idle wording.
                wait_bytes("○".encode())
            assert b"audioanalysisunavailable" not in cleaned(bytes(phase)),"obsolete spectrum placeholder"
            assert b"j/kmove" not in cleaned(bytes(phase)),"persistent shortcut footer"
            assert b"0:00/" not in cleaned(bytes(phase)),"idle browsing retained an empty progress/header block"
            second=subprocess.run(args,stdin=subprocess.DEVNULL,capture_output=True,timeout=5)
            assert second.returncode!=0 and b"another player instance" in second.stderr,second.stderr
            if demo:
                wait_for([b"weekly"])
                assert b"noaudio" not in cleaned(bytes(phase)),"obsolete persistent audio hint"
                wait_bytes(b"a=t")
                # Finish cold preview loading and the startup settled-resize repaint
                # before measuring whether navigation reuses already uploaded images.
                wait_bytes(b"c=10,r=5")
                settle(0.5)
                idle_ids=re.findall(rb"\x1b_Ga=[tT][^;]*?\bi=([0-9]+)",bytes(phase))
                assert idle_ids and all(int(image_id)&0x80000000 for image_id in idle_ids),"idle header uploaded now-playing pixels instead of only the selection preview"
                send(b"j");settle()
                assert b"a=T" not in phase and b"a=t" not in phase and b"d=A" not in phase and b"d=I" not in phase,"navigation retransmitted album artwork"
                send(b"k");settle()
                send(b"\r");wait_for([b"asmallbrightthing",b"#",b"title",b"artist",b"album",b"duration",b"artist:"])
                # One table row fits at 100x13 (heading row 10, data row 11).
                # Wheel moves the viewport, not the selected track; click the
                # newly visible row, then keyboard navigation restores follow.
                phase.clear();fcntl.ioctl(slave,termios.TIOCSWINSZ,struct.pack("HHHH",13,100,1000,260));os.kill(child.pid,signal.SIGWINCH)
                settle()
                send(b"\x1b[<65;10;11M");wait_for([b"stillhere"])
                assert "▶".encode() not in phase,"wheel started playback"
                send(b"\x1b[<0;10;11M\x1b[<0;10;11m")
                wait_for(["▸".encode(), b"stillhere"])
                assert "▶".encode() not in phase,"first row click started playback"
                send(b"kkk");wait_for(["▸1".encode()])
                phase.clear();fcntl.ioctl(slave,termios.TIOCSWINSZ,struct.pack("HHHH",30,100,1000,600));os.kill(child.pid,signal.SIGWINCH)
                settle()
                # The preview is above the bottom strip even before playback.
                phase.clear();fcntl.ioctl(slave,termios.TIOCSWINSZ,struct.pack("HHHH",30,101,1010,600));os.kill(child.pid,signal.SIGWINCH)
                wait_for([b"artist:",b"album:",b"#",b"title"])
                assert b"artist:" in cleaned(bytes(phase)) and b"album:" in cleaned(bytes(phase)),"preview labels absent before play"
                assert b"added:" not in cleaned(bytes(phase)) and b"saved:" not in cleaned(bytes(phase)),"selection preview retained added/saved label"
                wait_bytes(b"c=10,r=5")
                ids={int(x) for x in re.findall(rb"a=[tT][^;]*,i=(\d+)",bytes(phase))}
                assert any(x >= 0x80000000 for x in ids),"native preview image upload missing"
                assert b"artist:" in cleaned(bytes(phase)),"preview must not trigger authorization"
                settle(0.4)
                send(b"v");settle()
                assert re.search(rb"a=d,d=i,i=[2-9][0-9]{9},p=1",bytes(phase)),"v did not hide preview placement"
                assert b"a=T" not in phase and b"a=t" not in phase and b"d=A" not in phase and b"d=I" not in phase,"hiding preview discarded cached artwork"
                send(b"v");settle()
                assert b"a=p,i=" in phase and b"a=T" not in phase and b"a=t" not in phase,"v did not reuse cached preview pixels"
                send(b"j");settle()
                assert b"a=T" not in phase and b"a=t" not in phase and b"d=A" not in phase and b"d=I" not in phase,"cached preview navigation retransmitted native artwork"
                send(b"k");settle()
                assert b"a=T" not in phase and b"a=t" not in phase and b"d=A" not in phase and b"d=I" not in phase,"cached preview navigation retransmitted native artwork"
                phase.clear();fcntl.ioctl(slave,termios.TIOCSWINSZ,struct.pack("HHHH",30,100,1000,600));os.kill(child.pid,signal.SIGWINCH)
                wait_for([b"artist:",b"album:"])
                assert b"added:" not in cleaned(bytes(phase)) and b"saved:" not in cleaned(bytes(phase)),"selection preview retained added/saved label"
                # Demo has no known added dates; the relative Added table column is covered by unit tests.
                assert b"added" not in cleaned(bytes(phase)),"unknown added-date column should be hidden"
                send(b"\r");wait_bytes("▶".encode())
                # Playback starts before its asynchronous header cover arrives.
                # Establish that baseline before attributing uploads to a mode key.
                until=time.monotonic()+6
                while not any(int(image_id)<0x80000000 for image_id in re.findall(rb"a=[tT][^;]*,i=(\d+)",bytes(phase))):
                    assert time.monotonic()<until,"playing header artwork did not load"
                    read_once()
                settle(0.25)
                send(b"y");wait_lyrics_terminal()
                assert b"a=T" not in phase and b"a=t" not in phase and b"d=A" not in phase and b"d=I" not in phase,"lyrics toggle retransmitted native PNG"
                send(b"f");wait_bytes(b"c=36,r=18")
                wait_lyrics_terminal()
                assert b"\x1b[5;33H" in phase,"native artwork origin not centered"
                assert re.search(rb"a=d,d=i,i=[2-9][0-9]{9},p=1",bytes(phase)),"F4 did not detach preview placement"
                settle()
                assert b"a=T" not in phase and b"a=t" not in phase,"first F4 retransmitted cached artwork"
                text=cleaned(bytes(phase))
                assert all(word not in text for word in (b"track:",b"artist:",b"album:",b"label:",b"released:")),"fullscreen field labels remain"
                assert b"a=p,i=" in phase and b",z=-1," in phase,"fullscreen artwork placement depth missing"
                # Demo has no label/release values; it cannot assert their image-row cursors.
                assert b"label" not in text and b"released" not in text,"unknown metadata should not be fabricated"
                assert b"f4/escreturn" not in text,"persistent F4 shortcut footer"
                # A real resize may discard terminal pixel storage: reupload once.
                phase.clear();fcntl.ioctl(slave,termios.TIOCSWINSZ,struct.pack("HHHH",32,110,1100,640));os.kill(child.pid,signal.SIGWINCH)
                wait_bytes(b"a=t");wait_bytes(b"c=40,r=20")
                assert b"\x1b[5;36H" in phase,"resized artwork not centered"
                settle()
                assert phase.count(b"a=t,")>=2 and phase.count(b"a=p,i=")>=2 and b",z=-1," in phase and b"c=40,r=20" in phase,"terminal reflow lost settled artwork reupload"
                phase.clear();fcntl.ioctl(slave,termios.TIOCSWINSZ,struct.pack("HHHH",30,100,1000,600));os.kill(child.pid,signal.SIGWINCH)
                wait_bytes(b"a=t");wait_bytes(b"c=36,r=18")
                assert b"\x1b[5;33H" in phase,"restored artwork not centered"
                settle()
                assert phase.count(b"a=t,")>=2 and phase.count(b"a=p,i=")>=2 and b",z=-1," in phase and b"c=36,r=18" in phase,"restored size lost settled artwork reupload"
                send(b"c");wait_for([b"#",b"title",b"asmallbrightthing"])
                settle()
                assert b"a=p,i=" in phase or b"c=10,r=5" in phase,"cached preview not revealed after F4"
                # F4 preserves lyrics; second y enters both without refetching artwork.
                send(b"y");wait_lyrics_terminal()
                assert b"a=T" not in phase and b"a=t" not in phase and b"d=A" not in phase and b"d=I" not in phase,"both toggle retransmitted native PNG"
                # Timing actions are menu-only; demo lyrics have no synchronized timings.
                send(b"m");wait_for([b"connectplayback"])
                # Demo cannot change its lyrics source; selecting the disabled item is inert.
                send(b"\x1b[H");settle(0.1)
                for _ in range(5):send(b"\x1b[B");settle(0.06)
                wait_for([b"lrclibfallbackunavailable"])
                send(b"\r");settle(0.15)
                assert child.poll() is None and b"uselrcliblyrics?" not in cleaned(bytes(phase)),"disabled demo lyrics source activated"
                send(b"\x1b[A");settle(0.06)
                send(b"\x1b[B");wait_for([b"lrclibfallbackunavailable"])
                send(b"\x1b");settle(0.15)
                assert b"a=T" not in phase and b"a=t" not in phase and b"d=A" not in phase and b"d=I" not in phase,"lyrics menu retransmitted native PNG"
                # F4 shares the four-mode cycle: both -> None -> spectrum.
                send(b"y");settle()
                assert b"a=T" not in phase and b"a=t" not in phase and b"d=A" not in phase and b"d=I" not in phase,"None toggle retransmitted native PNG"
                send(b"y");settle()
                assert b"a=T" not in phase and b"a=t" not in phase and b"d=A" not in phase and b"d=I" not in phase,"spectrum toggle retransmitted native PNG"
                # Diagnostics is an independent screen: no browsing reads, image upload,
                # or global graphics deletion merely from opening/closing it.
                send(b"d");wait_for([b"logs",b"live",b"applicationservicestarted"])
                assert b"a=T" not in phase and b"a=t" not in phase and b"d=A" not in phase and b"d=I" not in phase,"F7 uploaded or globally deleted artwork"
                assert b"a=d,d=i" in phase,"F7 did not detach native placement"
                assert not any(word in cleaned(bytes(phase)) for word in (b"#titleartistalbumduration",b"artist:",b"album:",b"selection")),"F7 leaked underlying table or preview"
                send(b"\x1b[5~");wait_for([b"paused"])
                send(b"\x1b[H");settle(0.15) # Home can be a no-op at the first entry.
                send(b"\x1b[F");wait_for([b"live"])
                send(b"\x1b");wait_for([b"#",b"title",b"asmallbrightthing"])
                assert b"a=T" not in phase and b"a=t" not in phase and b"d=A" not in phase and b"d=I" not in phase,"F7 return retransmitted artwork"
                send(b"s");wait_for([b"search",b"localfirst"])
                send(b"qQYfmdh");settle(0.1);assert child.poll() is None,"typing shortcut letters quit the app"
                assert b"uselrcliblyrics?" not in cleaned(bytes(phase)),"Y in editor opened permission panel"
                send(b"\x1b");settle(0.15);assert child.poll() is None
                # The one search entry stays local on a cached hit, and falls
                # through to mixed catalog results only for an honest miss.
                send(b"s");wait_for([b"search",b"localfirst"])
                send(b"Midnight\r");wait_for([b"savedsearch",b"midnightsignal"])
                send(b"\x7f");wait_for([b"tracks",b"asmallbrightthing"])
                send(b"s");wait_for([b"search",b"localfirst"])
                send(b"zarlamp-no-local-hit\r");wait_for([b"artists",b"albums",b"tracks",b"noresults"])
                send(b"\x7f");wait_for([b"#",b"title",b"asmallbrightthing"])
                send(b"/");wait_for([b"search",b"localfirst"])
                send(b"\x1b");settle(0.15)
                send(b"h");wait_for([b"help",b"enteropenorplay"])
                # Page through the grouped reference, not a fixed number of pages.
                help_seen=bytearray(phase)
                for _ in range(20):
                    if all(word in cleaned(bytes(help_seen)) for word in (b"llibrary",b"eenqueueselectedtrack",b"ctrl-equeueselectedtracknext",b"spaceplay/pause")):break
                    send(b"\x1b[6~");settle(0.15);help_seen.extend(phase)
                assert all(word in cleaned(bytes(help_seen)) for word in (b"llibrary",b"eenqueueselectedtrack",b"ctrl-equeueselectedtracknext",b"spaceplay/pause")),"grouped help lost view, selection or media controls"
                send(b"\x1b");settle(0.15);assert child.poll() is None,"Esc did not close Help"
                # Queue append and Play next use different controls and feedback.
                # Ctrl-E must not interrupt playback; the service contract also
                # verifies exact ordering, duplicates and context resumption.
                send(b"j");settle(0.1)
                send(b"e");wait_for([b"enqueued:","stillhere—静かな夜".encode()])
                send(b"k");settle(0.1)
                send(b"\x05");wait_for([b"queuednext:",b"asmallbrightthing"])
                send(b"q");wait_for([b"queue",b"asmallbrightthing","stillhere—静かな夜".encode()])
                send(b"\x7f");wait_for([b"tracks"])
                send(b"l");wait_for([b"playlists",b"artists",b"albums"])
                send(b"c");wait_for([b"#",b"title",b"asmallbrightthing"])
                # Current Tracks -> Queue -> Backspace and Tracks -> Library ->
                # Backspace must restore the immediately previous Tracks page.
                send(b"q");wait_for([b"queue"])
                send(b"\x7f");settle(0.25)
                send(b"l");wait_for([b"playlists",b"artists",b"albums"])
                send(b"\x7f");settle(0.25)
                send(b"l");wait_for([b"playlists",b"artists",b"albums"])
                send(b"c");wait_for([b"#",b"title",b"asmallbrightthing"])
                send(b"\x1b[3~");wait_for([b"playlists",b"artists",b"albums"])
                send(b"c");wait_for([b"#",b"title",b"asmallbrightthing"])
                wait_for([b"asmallbrightthing",b"#",b"title"])
                # Force a size redraw to inspect complete volume text rather than
                send(b"+");settle(0.15);phase.clear()
                fcntl.ioctl(slave,termios.TIOCSWINSZ,struct.pack("HHHH",24,81,810,480));os.kill(child.pid,signal.SIGWINCH)
                wait_for(["🔊75%".encode()])
                send(b"-");settle(0.15);phase.clear()
                fcntl.ioctl(slave,termios.TIOCSWINSZ,struct.pack("HHHH",24,80,800,480));os.kill(child.pid,signal.SIGWINCH)
                wait_for(["🔊70%".encode()])
            else:
                wait_for([b"connectviammenu"])
                send(b"d");wait_for([b"logs",b"live",b"applicationservicestarted"])
                assert b"passphrase" not in cleaned(bytes(phase)),"disconnected diagnostics requested credentials"
                send(b"\x1b");wait_for([b"playlists",b"artists",b"albums"])
                send(b"y");wait_for([b"connecttospotifyforlyrics"])
                assert child.poll() is None and b"uselrcliblyrics?" not in cleaned(bytes(phase)),"disconnected lyrics toggle exited or opened permission"
                assert b"passphrase" not in cleaned(bytes(phase)),"disconnected lyrics requested credentials"
                send(b"Y");settle(0.2)
                assert b"uselrcliblyrics?" not in cleaned(bytes(phase)),"disconnected Y opened permission panel"
                assert b"passphrase" not in cleaned(bytes(phase)),"disconnected Y requested credentials"
                # The disconnected authorization entry remains selectable but disabled.
                send(b"m");wait_for([b"connectplayback"])
                send(b"\x1b[H");settle(0.1)
                send(b"\x1b[B");wait_for([b"connectplaybackfirst"])
                send(b"\r");settle(0.15)
                send(b"\x1b[A");settle(0.06)
                send(b"\x1b[B");wait_for([b"connectplaybackfirst"])
                assert b"entertoauthorizesavedcollections" not in cleaned(bytes(phase)),"disconnected authorization opened confirmation"
                assert b"passphrase" not in cleaned(bytes(phase)),"disabled authorization requested credentials"
                send(b"\x1b");settle(0.2)
                assert child.poll() is None and b"password" not in cleaned(bytes(phase)),"menu cancel failed"
            send(b"\x11") # Ctrl-Q in raw mode, not the printable q Queue key.
            until=time.monotonic()+5
            while child.poll() is None and time.monotonic()<until:read_once()
            assert child.poll()==0,f"quit failed: {child.poll()} {cleaned(bytes(output))[-1200:]!r}"
            while select.select([master],[],[],0)[0]:output.extend(os.read(master,65536))
            assert b"\x1b[?1049l" in output,"alternate screen not restored"
            for command in re.findall(rb"\x1b_G(.*?)\x1b\\",bytes(output),flags=re.S):
                assert not re.search(rb"(?:^|,)d=[aA](?:,|$)",command),f"global graphics deletion: {command!r}"
                if re.search(rb"(?:^|,)a=d(?:,|$)",command):
                    assert re.search(rb"(?:^|,)d=[iI],i=[1-9][0-9]*(?:,|$)",command),f"unscoped graphics deletion: {command!r}"
            assert termios.tcgetattr(slave)[3]&termios.ICANON,"raw mode not restored"
            assert not (Path(profile)/"credentials/session.enc").exists(),"offline test created credentials"
            assert not (Path(profile)/"credentials/library.enc").exists(),"offline test created library credentials"
            if demo:
                # Relaunch the same temporary profile: restore only the browse
                # selection, without Enter, playback, pairing or metadata access.
                child.wait(timeout=2)
                phase.clear();output.clear()
                child=subprocess.Popen(args,stdin=slave,stdout=slave,stderr=slave,env=env)
                wait_for([b"lastplayed",b"#",b"title",b"asmallbrightthing"])
                settle(0.8)
                assert b"0:00/" not in cleaned(bytes(phase)) and "▶".encode() not in phase,"restored selection started playback"
                send(b"\x11")
                until=time.monotonic()+5
                while child.poll() is None and time.monotonic()<until:read_once()
                assert child.poll()==0,"restarted profile did not quit cleanly"
                assert termios.tcgetattr(slave)[3]&termios.ICANON,"restart left raw mode enabled"
                print("PASS: same-profile restart restores last-played selection without autoplay or auth")
            print("PASS:","demo mouse wheel/click/table/artwork reuse/f/terminal lyrics/both/d/input/menu/preview labels/Delete/help/resize/Ctrl-Q" if demo else "normal disconnected d/lyrics/disabled auth/startup/Ctrl-Q", "; instance exclusion, no auth, terminal restored")
        finally:
            if child is not None:
                if child.poll() is None:child.terminate()
                try:child.wait(timeout=2)
                except subprocess.TimeoutExpired:child.kill();child.wait()
            os.close(master);os.close(slave)
run(True)
run(False)
