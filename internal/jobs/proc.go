package jobs

import (
	"context"
	"os"
	"os/exec"
	"syscall"

	"github.com/cheetahbyte/project-callosum/internal/localtools"
)

type process struct {
	cmd   *exec.Cmd
	group *localtools.Group
	out   *os.File
}

func launch(dir string, argv, env []string) (*process, error) {
	group, err := localtools.StartGroup(context.Background())
	if err != nil {
		return nil, err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		group.Kill()
		return nil, err
	}
	cmd := exec.CommandContext(context.Background(), argv[0], argv[1:]...) //nolint:gosec // G204: intentional execution of the user's command, see Manager.Start
	cmd.Dir, cmd.Env = dir, env
	cmd.Stdout, cmd.Stderr = outW, outW
	group.Join(cmd)
	err = cmd.Start()
	_ = outW.Close()
	if err != nil {
		_ = outR.Close()
		group.Kill()
		return nil, err
	}
	return &process{cmd: cmd, group: group, out: outR}, nil
}

func (p *process) pid() int { return p.cmd.Process.Pid }

func (p *process) terminate() { p.group.Signal(syscall.SIGTERM) }

func (p *process) kill() { p.group.Signal(syscall.SIGKILL) }

func (p *process) wait() int {
	_ = p.cmd.Wait()
	return localtools.ExitCode(p.cmd.ProcessState)
}

func (p *process) release() { p.group.Kill() }
