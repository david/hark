package executor

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"unicode/utf8"
)

func Exec(req Request, limit int64, spillDir string) (Response, error) {
	var files [3]*os.File
	for i := range files {
		f, err := scratch()
		if err != nil {
			return Response{}, err
		}
		defer f.Close()
		files[i] = f
	}
	stdin, stdout, stderr := files[0], files[1], files[2]
	if _, err := stdin.WriteString(req.Stdin); err != nil {
		return Response{}, err
	}
	if _, err := stdin.Seek(0, io.SeekStart); err != nil {
		return Response{}, err
	}
	cmd := exec.Command("bash", "-c", req.Command)
	cmd.Env = os.Environ()
	for name, value := range req.Env {
		cmd.Env = append(cmd.Env, name+"="+value)
	}
	// Files, not pipes: a command's background processes keep them open, and Run would wait for them.
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	code, err := exitCode(cmd.Run())
	if err != nil {
		return Response{}, err
	}
	out, err := collect(stdout, "stdout", limit, spillDir)
	if err != nil {
		return Response{}, err
	}
	errText, err := collect(stderr, "stderr", limit, spillDir)
	if err != nil {
		return Response{}, err
	}
	return Response{ExitCode: code, Stdout: out, Stderr: errText}, nil
}

func scratch() (*os.File, error) {
	f, err := os.CreateTemp("", "hark-exec-*")
	if err != nil {
		return nil, err
	}
	if err := os.Remove(f.Name()); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// pread, because background processes still share the file offset.
func collect(f *os.File, name string, limit int64, spillDir string) (string, error) {
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	c := &capture{name: name, limit: limit, dir: spillDir}
	_, err = io.Copy(c, io.NewSectionReader(f, 0, info.Size()))
	c.close()
	return c.text(), err
}

func exitCode(err error) (int, error) {
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		return 0, nil
	case errors.As(err, &exitErr):
		if status, ok := exitErr.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			return 128 + int(status.Signal()), nil
		}
		return exitErr.ExitCode(), nil
	}
	return 0, err
}

type capture struct {
	name  string
	limit int64
	dir   string

	head     []byte
	total    int64
	spill    *os.File
	spillErr error
}

func (c *capture) Write(p []byte) (int, error) {
	previous := c.total
	c.total += int64(len(p))
	if c.limit == 0 || c.total <= c.limit {
		c.head = append(c.head, p...)
		return len(p), nil
	}
	if previous <= c.limit {
		c.head = append(c.head, p[:c.limit-previous]...)
		c.openSpill()
		c.save(c.head[:previous])
	}
	c.save(p)
	return len(p), nil
}

func (c *capture) openSpill() {
	if c.dir == "" {
		return
	}
	if err := os.MkdirAll(c.dir, 0o700); err != nil {
		c.spillErr = err
		return
	}
	c.spill, c.spillErr = os.CreateTemp(c.dir, c.name+"-*.txt")
}

func (c *capture) save(p []byte) {
	if c.spill == nil || c.spillErr != nil {
		return
	}
	_, c.spillErr = c.spill.Write(p)
}

func (c *capture) close() {
	if c.spill != nil {
		if err := c.spill.Close(); c.spillErr == nil {
			c.spillErr = err
		}
	}
}

func (c *capture) text() string {
	if c.limit == 0 || c.total <= c.limit {
		return strings.ToValidUTF8(string(c.head), "�")
	}
	marker := fmt.Sprintf("[truncated: %s total]", FormatSize(c.total))
	switch {
	case c.spillErr != nil:
		marker = fmt.Sprintf("[truncated: %s total; the full output could not be saved: %v]", FormatSize(c.total), c.spillErr)
	case c.spill != nil:
		marker = fmt.Sprintf("[truncated: %s total, full output at %s]", FormatSize(c.total), c.spill.Name())
	}
	return strings.ToValidUTF8(string(cutAtRune(c.head)), "�") + "\n" + marker
}

func cutAtRune(b []byte) []byte {
	for i := len(b) - 1; i >= 0 && i >= len(b)-utf8.UTFMax; i-- {
		if utf8.RuneStart(b[i]) {
			if !utf8.FullRune(b[i:]) {
				return b[:i]
			}
			break
		}
	}
	return b
}
