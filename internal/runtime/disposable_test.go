package runtime_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/computer"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const (
	disposableID    = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	disposableImage = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func TestDisposableSurvivesClientDisconnectUntilExplicitRetirement(t *testing.T) {
	engine := newSyntheticDocker(t)
	ctx, disconnect := context.WithCancel(t.Context())
	first := engine.runtime(t, "owner-one")
	got, err := first.ProvisionDisposable(ctx)
	disconnect()
	if err != nil || got.ID != disposableID || got.State != "exited" || got.ExitCode != 0 {
		t.Fatalf("provision = %+v, %v", got, err)
	}
	// A new Runtime with a different Workspace and no saved Callosum state
	// reconnects to the engine's existing container, without another start.
	next := engine.runtime(t, "owner-one")
	inspected, err := next.InspectDisposable(t.Context(), got.ID)
	if err != nil || inspected != got {
		t.Fatalf("reconnect = %+v, %v, want %+v", inspected, err, got)
	}
	if err := next.RetireDisposable(t.Context(), got.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := next.InspectDisposable(t.Context(), got.ID); err == nil {
		t.Fatal("retired container remained inspectable")
	}
	engine.expectCalls(t, "image inspect\ncontainer create\ncontainer inspect\ncontainer start\ncontainer wait\ncontainer logs\ncontainer inspect\ncontainer inspect\ncontainer inspect\ncontainer rm\ncontainer inspect\n")
}

func TestDisposableRetireRequiresExactOwnedInactiveIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, id, owner, fault string
		wantInspect            bool
	}{
		{"short ID", disposableID[:12], "owner-one", "", false},
		{"flag", "--force", "owner-one", "", false},
		{"another owner", disposableID, "owner-two", "", true},
		{"different full ID returned", disposableID, "owner-one", "wrong-id", true},
		{"missing creation label", disposableID, "owner-one", "missing-creation", true},
		{"running", disposableID, "owner-one", "running", true},
		{"missing exit status", disposableID, "owner-one", "missing-exit", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newSyntheticDocker(t)
			owner := e.runtime(t, "owner-one")
			if _, err := owner.ProvisionDisposable(t.Context()); err != nil {
				t.Fatal(err)
			}
			e.set(t, "calls", "")
			e.set(t, "fault", tc.fault)
			if err := e.runtime(t, tc.owner).RetireDisposable(t.Context(), tc.id); err == nil {
				t.Fatal("unverified or active container retired")
			}
			want := ""
			if tc.wantInspect {
				want = "container inspect\n"
			}
			e.expectCalls(t, want)
			e.set(t, "fault", "")
			if _, err := owner.InspectDisposable(t.Context(), disposableID); err != nil {
				t.Fatalf("original container did not survive refusal: %v", err)
			}
		})
	}
}

func TestDisposableUncertainEffectsAreNotRetried(t *testing.T) {
	for _, tc := range []struct {
		fault, calls string
		verified     bool
	}{
		{"create-lost", "image inspect\ncontainer create\n", false},
		{"create-short", "image inspect\ncontainer create\n", false},
		{"create-wrong-token", "image inspect\ncontainer create\ncontainer inspect\n", false},
		{"start-lost", "image inspect\ncontainer create\ncontainer inspect\ncontainer start\n", true},
		{"start-short", "image inspect\ncontainer create\ncontainer inspect\ncontainer start\n", true},
		{"wait-lost", "image inspect\ncontainer create\ncontainer inspect\ncontainer start\ncontainer wait\n", true},
		{"rm-lost", "container inspect\ncontainer rm\n", true},
		{"rm-short", "container inspect\ncontainer rm\n", true},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			e := newSyntheticDocker(t)
			rt := e.runtime(t, "owner-one")
			if strings.HasPrefix(tc.fault, "rm-") {
				if _, err := rt.ProvisionDisposable(t.Context()); err != nil {
					t.Fatal(err)
				}
				e.set(t, "calls", "")
				e.set(t, "fault", tc.fault)
				if err := rt.RetireDisposable(t.Context(), disposableID); !errors.Is(err, computer.ErrDisposableUncertain) {
					t.Fatalf("retire = %v, want uncertainty", err)
				}
			} else {
				e.set(t, "fault", tc.fault)
				got, err := rt.ProvisionDisposable(t.Context())
				if !errors.Is(err, computer.ErrDisposableUncertain) || (got.ID == disposableID) != tc.verified || got.State != "" {
					t.Fatalf("provision = %+v, %v; want uncertainty and verified ID=%v but no claimed state", got, err, tc.verified)
				}
			}
			e.expectCalls(t, tc.calls)
		})
	}
}

func TestDisposableRejectsVolumesAndUnverifiedImageBeforeCreate(t *testing.T) {
	for _, fault := range []string{"volume", "wrong-image"} {
		t.Run(fault, func(t *testing.T) {
			e := newSyntheticDocker(t)
			e.set(t, "fault", fault)
			if _, err := e.runtime(t, "owner-one").ProvisionDisposable(t.Context()); err == nil || errors.Is(err, computer.ErrDisposableUncertain) {
				t.Fatalf("provision = %v; want a preflight refusal", err)
			}
			e.expectCalls(t, "image inspect\n")
		})
	}
}

func TestDisposableIsOptIn(t *testing.T) {
	rt := runtime.New(runtime.Options{})
	if _, err := rt.ProvisionDisposable(t.Context()); !errors.Is(err, computer.ErrDisposableUnavailable) {
		t.Fatalf("provision = %v", err)
	}
	if _, err := rt.InspectDisposable(t.Context(), disposableID); !errors.Is(err, computer.ErrDisposableUnavailable) {
		t.Fatalf("inspect = %v", err)
	}
	if err := rt.RetireDisposable(t.Context(), disposableID); !errors.Is(err, computer.ErrDisposableUnavailable) {
		t.Fatalf("retire = %v", err)
	}
}

func (e syntheticDocker) set(t *testing.T, name, data string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(e.dir, name), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

type syntheticDocker struct{ dir, exe string }

func newSyntheticDocker(t *testing.T) syntheticDocker {
	t.Helper()
	dir := t.TempDir()
	exe := filepath.Join(dir, "synthetic-engine")
	if err := os.WriteFile(exe, []byte(dockerScript), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(exe, 0o700); err != nil { //nolint:gosec // G302: this owner-only temporary fixture must be executable.
		t.Fatal(err)
	}
	return syntheticDocker{dir: dir, exe: exe}
}

func (e syntheticDocker) runtime(t *testing.T, owner string) *runtime.Runtime {
	t.Helper()
	provider, err := computer.NewDockerDisposable(computer.DockerDisposableConfig{Executable: e.exe, Owner: owner, ImageID: disposableImage})
	if err != nil {
		t.Fatal(err)
	}
	return runtime.New(runtime.Options{Workspace: t.TempDir(), Disposable: provider})
}

func (e syntheticDocker) expectCalls(t *testing.T, want string) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(e.dir, "calls"))
	if err != nil || string(got) != want {
		t.Fatalf("engine calls = %q, %v; want %q", got, err, want)
	}
}

// Only shell builtins, fixed synthetic identities and state within t.TempDir.
// This also rejects unexpected args (including extra flags, commands or IDs).
const dockerScript = `#!/bin/sh
set -eu
cd "${0%/*}"
id=` + disposableID + `
image=` + disposableImage + `
fault=
if [ -f fault ]; then read -r fault < fault || :; fi
printf '%s %s\n' "$1" "$2" >> calls
case "$1 $2" in
'image inspect')
 [ "$#" -eq 6 ] && [ "$3" = --format ] && [ "$5" = -- ] && [ "$6" = "$image" ] || exit 1
 volumes=null
 if [ "$fault" = volume ]; then volumes='{"/not-used":{}}'; fi
 [ "$4" = '{"id":{{json .Id}},"volumes":{{json .Config.Volumes}}}' ]
 if [ "$fault" = wrong-image ]; then image=${image%b}c; fi
 printf '{"id":"%s","volumes":%s}\n' "$image" "$volumes"
 ;;
'container create')
 shift 2
 [ "$#" -eq 16 ]
 [ "$1 $2 $3 $4 $5" = '--pull=never --network=none --read-only --cap-drop=ALL --security-opt=no-new-privileges' ]
 [ "$6 $7 $8 $9 ${10}" = '--user=65534:65534 --pids-limit=32 --memory=64m --cpus=1 --no-healthcheck' ]
 [ "${11}" = --log-driver=local ]
 case "${12}" in --label=io.callosum.disposable.owner=*) printf '%s\n' "${12##*=}" > owner ;; *) exit 1 ;; esac
 case "${13}" in --label=io.callosum.disposable.creation=*) printf '%s\n' "${13##*=}" > creation ;; *) exit 1 ;; esac
 [ "${14} ${15} ${16}" = "--entrypoint=/bin/echo $image callosum-disposable-ok" ]
 [ ! -f state ]
 printf 'created\n' > state
 case "$fault" in
 create-lost) exit 1 ;;
 create-short) printf 'short-id\n'; exit 0 ;;
 create-wrong-token) printf 'wrong-creation\n' > creation ;;
 esac
 printf '%s\n' "$id"
 ;;
'container inspect')
 [ "$#" -eq 6 ] && [ "$3" = --format ] && [ "$5" = -- ] && [ "$6" = "$id" ] || exit 1
 read -r owner < owner
 read -r creation < creation
 read -r state < state
 [ "$state" != removed ]
 case "$fault" in
 wrong-id) id=${id%a}b ;;
 missing-creation) creation= ;;
 running) state=running ;;
 missing-exit) printf '{"id":"%s","owner":"%s","creation":"%s","image":"%s","state":"%s"}\n' "$id" "$owner" "$creation" "$image" "$state"; exit 0 ;;
 esac
 printf '{"id":"%s","owner":"%s","creation":"%s","image":"%s","state":"%s","exit_code":0}\n' "$id" "$owner" "$creation" "$image" "$state"
 ;;
'container start')
 [ "$#" -eq 4 ] && [ "$3" = -- ] && [ "$4" = "$id" ] || exit 1
 read -r state < state
 [ "$state" = created ]
 printf 'exited\n' > state
 case "$fault" in start-lost) exit 1 ;; start-short) exit 0 ;; esac
 printf '%s\n' "$id"
 ;;
'container wait')
 [ "$#" -eq 4 ] && [ "$3" = -- ] && [ "$4" = "$id" ] || exit 1
 read -r state < state
 [ "$state" = exited ]
 [ "$fault" != wait-lost ]
 printf '0\n'
 ;;
'container logs')
 [ "$#" -eq 4 ] && [ "$3" = -- ] && [ "$4" = "$id" ] || exit 1
 printf 'callosum-disposable-ok\n'
 ;;
'container rm')
 [ "$#" -eq 4 ] && [ "$3" = -- ] && [ "$4" = "$id" ] || exit 1
 read -r state < state
 [ "$state" = exited ]
 printf 'removed\n' > state
 case "$fault" in rm-lost) exit 1 ;; rm-short) exit 0 ;; esac
 printf '%s\n' "$id"
 ;;
*) exit 1 ;;
esac
`
