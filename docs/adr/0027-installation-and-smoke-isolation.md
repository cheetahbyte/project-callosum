# Keep service upgrades separate from user installs

A user's CLI can change independently of the systemd executable. Query the installation with the new CLI as the invoking user because older clients may not understand hub inventory. Only pass known units to privileged operations. Batch restarts preserve stopped services; naming one explicitly can start it. Keep the legacy executable path usable for units that still dispatch by basename, and roll it back if switching the CLI fails.

Native service management acts on the account home and refuses an alternate home. A label-bound digest distinguishes managed definitions from foreign or edited ones; it is not protection against the account owner. Recheck the installed definition after any pairing step, and restore the old service if replacement fails. Only a verified macOS app helper names the app bundle, so Local Network access and login items are attributed to the right app.

## Verification

Exercise upgrades against isolated paths and a substitute service manager. Use short private state paths because macOS temporary paths can exhaust the Unix socket limit. Bypass inherited proxies so fixture traffic stays local. A detached client exit or a killed follower must leave the hosted run observable from a fresh process without submitting it again. Keep provider counters across reconnects and restarts so accidental replays are visible, and hold the provider response until concurrent clients attach rather than assuming an ordering from elapsed time.
