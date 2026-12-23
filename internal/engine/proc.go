package engine

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/Akshat030307/joypad/internal/proc"
)

// run executes a command, passing each output line to onLine. Carriage returns
// count as line ends so progress bars are visible. On failure the error carries
// the last lines of output.
func run(ctx context.Context, env []string, onLine func(string), name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), env...)
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw

	var tail []string
	read := make(chan struct{})
	go func() {
		defer close(read)
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 64<<10), 8<<20)
		sc.Split(splitLines)
		for sc.Scan() {
			line := strings.TrimRight(sc.Text(), " \t")
			if line == "" {
				continue
			}
			tail = append(tail, line)
			if len(tail) > 12 {
				tail = tail[1:]
			}
			onLine(line)
		}
		_, _ = io.Copy(io.Discard, pr)
	}()

	done, err := proc.Spawn(cmd)
	if err != nil {
		pw.Close()
		<-read
		return err
	}
	select {
	case err = <-done:
	case <-ctx.Done():
		proc.Terminate(cmd, done)
		err = ctx.Err()
	}
	pw.Close()
	<-read
	if err != nil && ctx.Err() == nil {
		return fmt.Errorf("%w\n%s", err, strings.Join(tail, "\n"))
	}
	return err
}

func splitLines(data []byte, eof bool) (int, []byte, error) {
	if i := bytes.IndexAny(data, "\r\n"); i >= 0 {
		return i + 1, data[:i], nil
	}
	if eof && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}
