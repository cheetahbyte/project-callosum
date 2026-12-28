# The full site, for later

Set aside while the coming soon page is live. Nothing here is built, tested or published.

To bring it back, move `src/` and `tests/` over the ones in `apps/website`, restore the dependencies from this folder's `package.json`, and add `optimizeDeps: { exclude: ['@orbiq-one/bot-mascot'] }` to `vite.config.ts`.

## Keep the demos true

Each demo follows a specification. Change them together.

| Demo | File | Specification |
| --- | --- | --- |
| Interrupt a run | `src/lib/run.ts`, `src/components/Talk.tsx` | [0013](../../../docs/specs/0001-execution-and-recovery.md#follow-ups-and-steering-0013) |
| Crash a run | `src/components/Recovery.tsx` | [0010](../../../docs/specs/0001-execution-and-recovery.md#recovery-0010) |
| Trace a file | `src/components/Trace.tsx` | [0008](../../../docs/specs/0004-storage-and-context.md#connected-work-history-0008) |
| Assistant | `src/components/Assistants.tsx` | [0059](../../../docs/specs/0009-assistants.md#one-assistant-across-projects-0059), [0062](../../../docs/specs/0009-assistants.md#custom-mascots-0062) |
| Close the laptop | `src/components/Away.tsx` | [0016](../../../docs/specs/0007-hosting-and-connectivity.md#local-hosted-connectivity-0016) |

Colour shows direction, as in a brain scan: red crosses between you and the agent, blue is the run, green is what is kept.

Ada is drawn by [bot-mascot](https://github.com/orbiq-one/bot-mascot), the desktop app's avatar renderer. Keep the revision in `package.json` equal to the one in `scripts/build-bot-mascot.sh`.
