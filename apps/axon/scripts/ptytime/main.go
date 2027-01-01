// Command ptytime times a program started on a fresh pseudo-terminal, the
// way a terminal emulator starts it. Each run measures from just before the
// fork until the text given with -until has arrived on the terminal's master
// side, and until the program exits. Runs of -base, timed from fork to exit
// on their own fresh terminal, are interleaved with the program's so that
// both see the same machine state.
//
//	ptytime [-runs N] [-warmup N] [-base /usr/bin/true] -until TEXT -- program [args]
//
// It prints one line of key=value pairs in milliseconds: the median, mean,
// 90th percentile, minimum, and maximum time to TEXT, the median time to
// exit, and the median time of -base from fork to exit.
// With -input TEXT, it types TEXT after -until arrives, measures from fork
// until TEXT is rendered, and kills the child. Use a readiness marker emitted
// after terminal echo is disabled. Each child has a ten-second timeout.
package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"math"
	"os"
	"os/exec"
	"slices"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func main() {
	runs := flag.Int("runs", 50, "timed runs")
	warmup := flag.Int("warmup", 5, "untimed runs before the timed ones")
	base := flag.String("base", "/usr/bin/true", "command timed between the program's runs; empty for none")
	until := flag.String("until", "", "text whose arrival on the terminal stops the clock (required)")
	input := flag.String("input", "", "after -until arrives, type this text (without Enter) and time until it is rendered; then kill the child")
	flag.Parse()
	if *until == "" || flag.NArg() == 0 || *runs < 1 || *warmup < 0 {
		fmt.Fprintln(os.Stderr, "usage: ptytime [-runs N] [-warmup N] [-base CMD] -until TEXT [-input TEXT] -- program [args]")
		os.Exit(2)
	}
	argv := flag.Args()
	var toText, toExit, baseExit []float64
	for i := -*warmup; i < *runs; i++ {
		if *base != "" {
			r, err := run([]string{*base}, nil, nil)
			if err != nil {
				fail("%s: %v", *base, err)
			}
			if i >= 0 {
				baseExit = append(baseExit, ms(r.exit))
			}
		}
		r, err := run(argv, []byte(*until), []byte(*input))
		if err != nil {
			fail("%s: %v\noutput: %q", argv[0], err, r.out)
		}
		if r.seen < 0 {
			fail("%s exited without writing %q\noutput: %q", argv[0], *until, r.out)
		}
		if i >= 0 {
			toText = append(toText, ms(r.seen))
			toExit = append(toExit, ms(r.exit))
		}
	}
	fmt.Printf("median=%.2f mean=%.2f p90=%.2f min=%.2f max=%.2f exit_median=%.2f base_median=%.2f runs=%d\n",
		quantile(toText, 0.5), mean(toText), quantile(toText, 0.9), slices.Min(toText), slices.Max(toText),
		quantile(toExit, 0.5), quantile(baseExit, 0.5), *runs)
}

type result struct {
	seen time.Duration // until want had arrived; -1 if it never did
	exit time.Duration // until the exit status was collected
	out  []byte
}

// run starts argv as the session leader of a new 120x40 pseudo-terminal,
// with that terminal as its standard input, output, and error.
func run(argv []string, want, input []byte) (result, error) { //nolint:gocognit // ordered state machine/dispatch shares local state; splitting would obscure control flow
	r := result{seen: -1}
	master, slave, err := openPty()
	if err != nil {
		return r, err
	}
	defer func() { _ = master.Close() }()
	if err := unix.IoctlSetWinsize(int(slave.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Row: 40, Col: 120}); err != nil {
		_ = slave.Close()
		return r, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...) // #nosec G204 -- command is user-supplied; running it is the tool's purpose
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}

	inputProbe := input
	var buf bytes.Buffer
	var seenAt time.Time
	drained := make(chan struct{})
	start := time.Now()
	if err := cmd.Start(); err != nil {
		_ = slave.Close()
		return r, err
	}
	_ = slave.Close()
	go func() {
		defer close(drained)
		b := make([]byte, 64*1024)
		for {
			n, err := master.Read(b)
			at := time.Now()
			if n > 0 {
				// Only the bytes that could complete a match are searched again.
				from := max(0, buf.Len()-len(want)+1)
				buf.Write(b[:n])
				if seenAt.IsZero() && len(want) > 0 && bytes.Contains(buf.Bytes()[from:], want) {
					if len(input) > 0 {
						// The first frame is painted after raw mode is enabled:
						// subsequent output is application rendering, not tty echo.
						if _, err := master.Write(input); err != nil {
							return
						}
						want, input = input, nil
						buf.Reset() // Only output after typing can acknowledge it.
					} else {
						seenAt = at
						if len(inputProbe) > 0 {
							_ = cmd.Process.Kill()
						}
					}
				}
			}
			if err != nil {
				return
			}
		}
	}()
	werr := cmd.Wait()
	r.exit = time.Since(start)
	// The child has exited and the parent's copy of the slave is closed, so
	// the master reads end once the remaining output is drained.
	<-drained
	r.out = buf.Bytes()
	if !seenAt.IsZero() {
		r.seen = seenAt.Sub(start)
	}
	if ctx.Err() != nil {
		return r, ctx.Err()
	}
	if len(inputProbe) > 0 && !seenAt.IsZero() {
		werr = nil // The probe deliberately kills the child after acknowledgement.
	}
	return r, werr
}

func ms(d time.Duration) float64 { return float64(d.Nanoseconds()) / 1e6 }

func mean(v []float64) float64 {
	var s float64
	for _, x := range v {
		s += x
	}
	return s / float64(len(v))
}

// quantile is the nearest-rank quantile q of v.
func quantile(v []float64, q float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := slices.Sorted(slices.Values(v))
	i := int(math.Ceil(q * float64(len(s))))
	return s[min(max(i-1, 0), len(s)-1)]
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "ptytime: "+format+"\n", args...)
	os.Exit(1)
}
