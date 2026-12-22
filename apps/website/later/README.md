# The full site, for later

Set aside while the coming soon page is live. Nothing here is built, tested or published.

To bring it back, move `src/` and `tests/` over the ones in `apps/website`, restore the dependencies from this folder's `package.json`, and add `optimizeDeps: { exclude: ['@orbiq-one/bot-mascot'] }` to `vite.config.ts`.

## Keep the demos true

Each demo follows a specification. Change them together.

| Demo | File | Specification |
| --- | --- | --- |
| Interrupt a run | `src/lib/run.ts`, `src/components/Talk.tsx` | [0013](../../../docs/specs/0013-follow-ups-and-steering.md) |
| Crash a run | `src/components/Recovery.tsx` | [0010](../../../docs/specs/0010-recovery.md) |
| Trace a file | `src/components/Trace.tsx` | [0008](../../../docs/specs/0008-work-history.md) |
| Assistant | `src/components/Assistants.tsx` | [0059](../../../docs/specs/0059-assistants-across-projects.md), [0062](../../../docs/specs/0062-custom-mascots.md) |
| Close the laptop | `src/components/Away.tsx` | [0016](../../../docs/specs/0016-hosted-connectivity.md) |

Colour shows direction, as in a brain scan: red crosses between you and the agent, blue is the run, green is what is kept.

Ada is drawn by [bot-mascot](https://github.com/orbiq-one/bot-mascot), the desktop app's avatar renderer. Keep the revision in `package.json` equal to the one in `scripts/build-bot-mascot.sh`.
