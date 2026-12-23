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
	size := info.Size()
	read := func(from, n int64) ([]byte, error) { return io.ReadAll(io.NewSectionReader(f, from, n)) }
	if limit == 0 || size <= limit {
		whole, err := read(0, size)
		return valid(whole), err
	}
	head, err := read(0, limit-limit/2)
	if err != nil {
		return "", err
	}
	tail, err := read(size-limit/2, limit/2)
	if err != nil {
		return "", err
	}
	head, tail = cutAtRune(head), startAtRune(tail)
	marker := fmt.Sprintf("[truncated: %s cut of %s total", FormatSize(size-int64(len(head)+len(tail))), FormatSize(size))
	advice := "Narrow the command."
	if spillDir != "" {
		if path, err := spill(io.NewSectionReader(f, 0, size), name, spillDir); err != nil {
			marker += fmt.Sprintf("; the full output could not be saved: %v", err)
		} else {
			marker += ", full output at " + path
			advice = "Narrow the command or read only the part you need from the file."
		}
	}
	return valid(head) + "\n" + marker + ". " + advice + "]\n" + valid(tail), nil
}

func spill(r io.Reader, name, dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, name+"-*.txt")
	if err != nil {
		return "", err
	}
	_, err = io.Copy(f, r)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return f.Name(), err
}

func valid(b []byte) string {
	return strings.ToValidUTF8(string(b), "�")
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

func startAtRune(b []byte) []byte {
	for i := 0; i < len(b) && i < utf8.UTFMax; i++ {
		if utf8.RuneStart(b[i]) {
			return b[i:]
		}
	}
	return b
}
