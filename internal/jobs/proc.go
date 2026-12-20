package jobs

import (
	"context"
	"os"
	"os/exec"
	"syscall"

	"github.com/cheetahbyte/project-callosum/internal/localtools"
)

// process is a launched command in a process group that does not outlive
// this process: the guarded group of the native shell (localtools.Group).
// Where that is not supported, no job can be launched.
type process struct {
	cmd   *exec.Cmd
	group *localtools.Group
	// out is the read end of the command's combined stdout and stderr.
	out *os.File
}

// launch starts argv in dir with env, stdin from /dev/null, and stdout and
// stderr joined in one pipe.
func launch(dir string, argv, env []string) (*process, error) {
	// The job's lifetime is its owner's, not a request's: only release
	// ends the group.
	group, err := localtools.StartGroup(context.Background())
	if err != nil {
		return nil, err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		group.Kill()
		return nil, err
	}
	// Running the user's command is the purpose of a job.
	cmd := exec.CommandContext(context.Background(), argv[0], argv[1:]...) //nolint:gosec // G204: intentional execution of the user's command, see Manager.Start
	cmd.Dir, cmd.Env = dir, env
	cmd.Stdout, cmd.Stderr = outW, outW // stdin is /dev/null
	group.Join(cmd)
	err = cmd.Start()
	_ = outW.Close() // the command holds its own copy
	if err != nil {
		_ = outR.Close()
		group.Kill()
		return nil, err
	}
	return &process{cmd: cmd, group: group, out: outR}, nil
}

func (p *process) pid() int { return p.cmd.Process.Pid }

// terminate asks the group to end.
func (p *process) terminate() { p.group.Signal(syscall.SIGTERM) }

// kill ends the group.
func (p *process) kill() { p.group.Signal(syscall.SIGKILL) }

// wait reaps the command and returns its exit code, 128 plus the signal
// number for a signalled command.
func (p *process) wait() int {
	// The outcome is in ProcessState; the error only restates it.
	_ = p.cmd.Wait()
	return localtools.ExitCode(p.cmd.ProcessState)
}

// release kills every process left in the group and reaps the guard.
func (p *process) release() { p.group.Kill() }
