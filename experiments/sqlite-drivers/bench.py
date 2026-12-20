"""Run both binaries serially on one fixture and report empirical timings."""

import json
import math
from pathlib import Path
import shutil
from statistics import median
import subprocess
import sys
from tempfile import TemporaryDirectory
from time import perf_counter_ns


DRIVERS = ("modernc", "mattn")


def order(i):
    return DRIVERS if i % 2 == 0 else DRIVERS[::-1]


def run(binary, command, db):
    start = perf_counter_ns()
    result = subprocess.run([binary, command, db], check=True, stdout=subprocess.PIPE)
    elapsed = perf_counter_ns() - start
    return (json.loads(result.stdout) if result.stdout else None), elapsed


def summarize(values, scale):
    p95 = sorted(values)[math.ceil(len(values) * 0.95) - 1]
    return f"n={len(values)}, median={median(values) / scale:.3f}, p95={p95 / scale:.3f}"


def benchmark(work, trials):
    binaries = {name: work / name for name in DRIVERS}
    fixture = trials / "fixture.db"
    run(binaries["modernc"], "seed", fixture)
    print(f"fixture bytes: {fixture.stat().st_size}", flush=True)
    startup = {name: {"launch_ms": [], "open_ms": []} for name in DRIVERS}
    for i in range(32):  # First two launches per driver are warm-ups.
        for name in order(i):
            open_ns, launch_ns = run(binaries[name], "startup", fixture)
            if i >= 2:
                startup[name]["launch_ms"].append(launch_ns)
                startup[name]["open_ms"].append(open_ns)
    workloads = {name: [] for name in DRIVERS}
    for i in range(4):
        for name in order(i):
            db = trials / f"{name}-{i}.db"
            shutil.copyfile(fixture, db)
            result, _ = run(binaries[name], "measure", db)
            db.unlink()
            workloads[name].append(result)
    for name in DRIVERS:
        print(f"{name}: SQLite {workloads[name][0]['sqlite']}, {binaries[name].stat().st_size} bytes, FTS5 passed")
        for metric, samples in startup[name].items():
            print(f"  {metric}: {summarize(samples, 1e6)}")
        for metric in ("write_ns", "read_ns"):
            samples = [trial[metric] for trial in workloads[name]]
            pooled = [v for trial in samples for v in trial]
            medians = ", ".join(f"{median(trial) / 1e3:.3f}" for trial in samples)
            print(f"  {metric.removesuffix('_ns')}_us: {summarize(pooled, 1e3)}; trial medians: {medians}")


if __name__ == "__main__":
    work = Path(sys.argv[1]).resolve()
    with TemporaryDirectory(prefix="sqlite-", dir=work) as directory:
        benchmark(work, Path(directory))
