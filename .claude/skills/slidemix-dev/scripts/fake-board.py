#!/usr/bin/env python3
"""Emulates a SlideMix/deej slider board on a pseudo-terminal.

Creates a pty, symlinks it at LINK and writes ~100 lines/s like
"800|500|650|300\\r\\n". Kill the process to simulate unplugging.

Example: fake-board.py /tmp/ttyFAKE --noise 1,6,20,1 --spikes 0,0,0.04,0 \\
             --move-flag /tmp/MOVE --move-input 4
"""
import argparse, os, random, sys, time

def ints(s): return [int(x) for x in s.split(",")]
def floats(s): return [float(x) for x in s.split(",")]

p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
p.add_argument("link", help="path of the symlink to create (the 'port' to configure)")
p.add_argument("--base", type=ints, default=[800, 500, 650, 300], help="resting raw value per input (0-1023)")
p.add_argument("--noise", type=ints, default=None, help="+/- jitter per input (default 1 each)")
p.add_argument("--spikes", type=floats, default=None, help="probability per reading of a +300 spike, per input")
p.add_argument("--move-flag", default=None, help="while this file exists, --move-input sweeps up and down")
p.add_argument("--move-input", type=int, default=1, help="1-based input that moves")
p.add_argument("--rate", type=float, default=100, help="lines per second")
p.add_argument("--seed", type=int, default=7)
a = p.parse_args()

n = len(a.base)
noise = a.noise or [1] * n
spikes = a.spikes or [0.0] * n
if len(noise) != n or len(spikes) != n:
    sys.exit("--base, --noise and --spikes need the same number of values")

master, slave = os.openpty()
if os.path.lexists(a.link):
    os.remove(a.link)
os.symlink(os.ttyname(slave), a.link)
print(f"{a.link} -> {os.ttyname(slave)} ({n} inputs)", flush=True)

random.seed(a.seed)
pos = list(a.base)
t = 0
while True:
    if a.move_flag and os.path.exists(a.move_flag):
        i = a.move_input - 1
        pos[i] = 100 + int(800 * abs(((t % 200) / 100) - 1))  # triangle sweep 100..900
    vals = []
    for i in range(n):
        v = pos[i] + random.randint(-noise[i], noise[i])
        if random.random() < spikes[i]:
            v += 300
        vals.append(max(0, min(1023, v)))
    try:
        os.write(master, ("|".join(map(str, vals)) + "\r\n").encode())
    except OSError:
        pass  # nobody reading; keep going
    t += 1
    time.sleep(1 / a.rate)
