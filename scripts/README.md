# Offline daily CLI smoke

```sh
go build -o ./callosum ./cmd/callosum   # or use an existing build
python3 scripts/daily-smoke.py ./callosum
```

Run on macOS or Linux with Python 3.9+ and Git on the system path. Each workflow gets a fresh temporary Git checkout and private Callosum state. The harness launches the supplied executable as a subprocess with a fresh environment and a scripted Soma v2 server on `127.0.0.1`. It uses no real credentials or provider; the only native commands are fixed fixture checks and a marker command that must be refused. Use a **trusted** executable: this is not an OS sandbox.

The smoke covers `find`/`grep`, a real failing check followed by edit and passing retest, offline history and cross-process resume without replay or inherited authority, and read-only permission denials. It prints `PASS`, `MISSING` (a required tool wasn't offered), or `FAIL` (including unsupported CLI syntax or protocol incompatibility). Missing or failed cases make the exit status nonzero; independent cases still run.

This is a small subset of the [Axon daily parity scenarios](../docs/research/axon-daily-parity.md), not a parity verdict. It does not exercise long-running jobs, context limits/handoff, settings or skills, Code Mode, or interactive terminal/hosted workflows. Scripted replies test the CLI, not model quality.
