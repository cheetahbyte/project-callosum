package computer

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	// ErrDisposableUnavailable means no engine command was sent.
	ErrDisposableUnavailable = errors.New("disposable container engine unavailable")
	// ErrDisposableIdentity means the requested container's identity or owner could not be verified.
	ErrDisposableIdentity = errors.New("disposable container identity not verified")
	// ErrDisposableUncertain means the effect of a dispatched operation could
	// not be confirmed. No retry or cleanup was attempted.
	ErrDisposableUncertain = errors.New("disposable operation effect is uncertain; not retried")
)

const (
	disposableOwnerLabel     = "io.callosum.disposable.owner"
	disposableCreationLabel  = "io.callosum.disposable.creation"
	disposableMarker         = "callosum-disposable-ok"
	disposableCommandTimeout = 30 * time.Second
	disposableOutputLimit    = 4096
	disposableInspectFormat  = `{"id":{{json .Id}},"owner":{{json (index .Config.Labels "` + disposableOwnerLabel + `")}},"creation":{{json (index .Config.Labels "` + disposableCreationLabel + `")}},"image":{{json .Image}},"state":{{json .State.Status}},"exit_code":{{json .State.ExitCode}}}`
)

var (
	disposableID    = regexp.MustCompile("^[a-f0-9]{64}$")
	disposableOwner = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$")
)

// DockerDisposableConfig is trusted operator configuration, not client input.
type DockerDisposableConfig struct {
	// Executable names the Docker CLI by absolute path; there is no PATH lookup.
	Executable string
	// Owner is a stable, distinct scope on the selected Docker engine. It is
	// a label, not a credential and not an isolation boundary from engine users.
	Owner string
	// ImageID is a preloaded, trusted Linux image's full sha256: ID. The image
	// must provide /bin/echo and declare no volumes. No image is pulled.
	ImageID string
}

// DockerDisposable owns a scoped, opt-in container lifecycle through the
// Docker CLI. It holds no sessions or local registry and is safe for concurrent
// use. Use the same Docker endpoint and owner when reconnecting.
type DockerDisposable struct{ cfg DockerDisposableConfig }

// DisposableInfo is a fresh, verified snapshot of a managed container.
type DisposableInfo struct {
	ID      string `json:"id"`
	ImageID string `json:"image"`
	State   string `json:"state"`
	// ExitCode is meaningful only for a terminal state.
	ExitCode int `json:"exit_code"`
}

// NewDockerDisposable validates configuration without invoking the engine.
func NewDockerDisposable(cfg DockerDisposableConfig) (*DockerDisposable, error) {
	if !filepath.IsAbs(cfg.Executable) || !disposableOwner.MatchString(cfg.Owner) || !validDisposableImage(cfg.ImageID) {
		return nil, errors.New("disposable configuration requires an absolute CLI path, a valid owner scope and a full sha256 image ID")
	}
	return &DockerDisposable{cfg: cfg}, nil
}

func validDisposableImage(id string) bool {
	hex, ok := strings.CutPrefix(id, "sha256:")
	return ok && disposableID.MatchString(hex)
}

// Provision creates a container, verifies its identity and runs a single fixed
// task to completion. Once verified, its ID is returned even if the task or a
// subsequent inspection fails. Only an explicit Retire can remove it.
func (d *DockerDisposable) Provision(ctx context.Context) (DisposableInfo, error) {
	if err := d.checkImage(ctx); err != nil {
		return DisposableInfo{}, err
	}
	creation := rand.Text()
	id, err := d.command(ctx, true, "container", "create", "--pull=never", "--network=none", "--read-only",
		"--cap-drop=ALL", "--security-opt=no-new-privileges", "--user=65534:65534", "--pids-limit=32",
		"--memory=64m", "--cpus=1", "--no-healthcheck", "--log-driver=local",
		"--label="+disposableOwnerLabel+"="+d.cfg.Owner, "--label="+disposableCreationLabel+"="+creation,
		"--entrypoint=/bin/echo", d.cfg.ImageID, disposableMarker)
	if err != nil {
		return DisposableInfo{}, err
	}
	info, err := d.inspect(ctx, id, creation)
	if err != nil || info.ImageID != d.cfg.ImageID || info.State != "created" {
		return DisposableInfo{}, fmt.Errorf("create: %w", ErrDisposableUncertain)
	}
	identity := DisposableInfo{ID: id, ImageID: info.ImageID}
	if taskErr := d.runTask(ctx, id); taskErr != nil {
		return identity, taskErr
	}
	finished, err := d.inspect(ctx, id, creation)
	if err != nil || finished.State != "exited" || finished.ExitCode != 0 {
		return identity, fmt.Errorf("confirm task: %w", ErrDisposableUncertain)
	}
	return finished, nil
}

func (d *DockerDisposable) checkImage(ctx context.Context) error {
	const format = `{"id":{{json .Id}},"volumes":{{json .Config.Volumes}}}`
	raw, err := d.command(ctx, false, "image", "inspect", "--format", format, "--", d.cfg.ImageID)
	if err != nil {
		return err
	}
	var image struct {
		ID      string          `json:"id"`
		Volumes json.RawMessage `json:"volumes"`
	}
	var declared map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &image); err != nil || image.ID != d.cfg.ImageID ||
		json.Unmarshal(image.Volumes, &declared) != nil || len(declared) != 0 {
		return errors.New("disposable image identity or empty volume configuration could not be verified; nothing created")
	}
	return nil
}

func (d *DockerDisposable) runTask(ctx context.Context, id string) error {
	if err := d.mutateContainer(ctx, "start", id); err != nil {
		return err
	}
	// Detached start does not tie the container's lifetime to our CLI process.
	// Once it succeeds, a lost wait result does not mean the task did not run.
	exit, err := d.command(ctx, false, "container", "wait", "--", id)
	if err != nil {
		return fmt.Errorf("wait: %w", ErrDisposableUncertain)
	}
	code, err := strconv.Atoi(exit)
	if err != nil || code < 0 {
		return fmt.Errorf("wait: %w", ErrDisposableUncertain)
	}
	if code != 0 {
		return fmt.Errorf("disposable synthetic task exited with code %d", code)
	}
	marker, err := d.command(ctx, false, "container", "logs", "--", id)
	if err != nil || marker != disposableMarker {
		return errors.New("disposable synthetic task output was not verified")
	}
	return nil
}

// Inspect reconnects to the container by exact full ID and verifies the owner.
func (d *DockerDisposable) Inspect(ctx context.Context, id string) (DisposableInfo, error) {
	return d.inspect(ctx, id, "")
}

func (d *DockerDisposable) inspect(ctx context.Context, id, creation string) (DisposableInfo, error) {
	if !disposableID.MatchString(id) {
		return DisposableInfo{}, ErrDisposableIdentity
	}
	raw, err := d.command(ctx, false, "container", "inspect", "--format", disposableInspectFormat, "--", id)
	if err != nil {
		return DisposableInfo{}, err
	}
	var parsed struct {
		ID       string `json:"id"`
		ImageID  string `json:"image"`
		State    string `json:"state"`
		ExitCode *int   `json:"exit_code"`
		Owner    string `json:"owner"`
		Creation string `json:"creation"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil || parsed.ID != id || !validDisposableImage(parsed.ImageID) ||
		parsed.Owner != d.cfg.Owner || parsed.Creation == "" || (creation != "" && parsed.Creation != creation) || parsed.State == "" || parsed.ExitCode == nil {
		return DisposableInfo{}, ErrDisposableIdentity
	}
	return DisposableInfo{ID: parsed.ID, ImageID: parsed.ImageID, State: parsed.State, ExitCode: *parsed.ExitCode}, nil
}

// Retire removes just the verified, inactive container. It does not force a
// stop, remove volumes or images, or search for other containers to remove.
func (d *DockerDisposable) Retire(ctx context.Context, id string) error {
	info, err := d.Inspect(ctx, id)
	if err != nil {
		return err
	}
	switch info.State {
	case "created", "exited", "dead":
		return d.mutateContainer(ctx, "rm", id)
	default:
		return errors.New("disposable container is not inactive; nothing removed")
	}
}

func (d *DockerDisposable) mutateContainer(ctx context.Context, action, id string) error {
	ack, err := d.command(ctx, true, "container", action, "--", id)
	if err != nil {
		return err
	}
	if ack != id {
		return fmt.Errorf("container %s: %w", action, ErrDisposableUncertain)
	}
	return nil
}

func (d *DockerDisposable) command(ctx context.Context, mutates bool, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, disposableCommandTimeout)
	defer cancel()
	// All arguments are fixed switches, constructor-validated configuration,
	// a per-create token or a verified full ID. No shell is involved.
	cmd := exec.CommandContext(ctx, d.cfg.Executable, args...) //nolint:gosec // G204: executable comes from trusted operator configuration.
	cmd.WaitDelay = time.Second
	var output disposableOutput
	cmd.Stdout = &output
	// Do not surface the CLI's stderr, which can include environment details.
	step := args[0] + " " + args[1]
	if err := cmd.Start(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("%s: %w", step, ErrDisposableUnavailable)
	}
	if err := cmd.Wait(); err != nil || output.exceeded {
		if mutates {
			return "", fmt.Errorf("%s: %w", step, ErrDisposableUncertain)
		}
		return "", fmt.Errorf("disposable engine did not confirm %s", step)
	}
	return strings.TrimSpace(output.buf.String()), nil
}

type disposableOutput struct {
	buf      bytes.Buffer
	exceeded bool
}

func (o *disposableOutput) Write(p []byte) (int, error) {
	keep := min(len(p), disposableOutputLimit-o.buf.Len())
	_, _ = o.buf.Write(p[:keep])
	o.exceeded = o.exceeded || keep < len(p)
	return len(p), nil
}
