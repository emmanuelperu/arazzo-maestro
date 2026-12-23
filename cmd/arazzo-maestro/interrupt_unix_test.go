//go:build !windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func buildBinary(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "arazzo-maestro")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

// waitExit waits up to limit for cmd to exit and checks its status.
func waitExit(t *testing.T, cmd *exec.Cmd, done <-chan error, limit time.Duration, wantCode int) {
	t.Helper()
	start := time.Now()
	select {
	case err := <-done:
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != wantCode {
			t.Errorf("exit = %v, want exit status %d", err, wantCode)
		}
		if elapsed := time.Since(start); elapsed > limit {
			t.Errorf("exited %v after the signal, want within %v", elapsed, limit)
		}
	case <-time.After(limit):
		_ = cmd.Process.Kill()
		<-done
		t.Errorf("still running %v after the signal, want exit status %d", limit, wantCode)
	}
}

func TestInterruptExitsPromptlyWith130(t *testing.T) {
	bin := buildBinary(t)
	dir := t.TempDir()
	// Reading a FIFO nobody writes to blocks until the writer closes: a
	// workload that never checks the context and never finishes alone.
	fifo := filepath.Join(dir, "never.arazzo.yaml")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}
	for _, args := range [][]string{
		{"view", fifo, "--output", filepath.Join(dir, "out")},
		{"lint", fifo},
	} {
		t.Run(args[0], func(t *testing.T) {
			cmd := exec.Command(bin, args...)
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			// Opening the FIFO for writing returns once the child has
			// opened it for reading: the child is then blocked in the read.
			opened := make(chan *os.File, 1)
			go func() {
				w, err := os.OpenFile(fifo, os.O_WRONLY, 0)
				if err != nil {
					t.Errorf("open fifo for writing: %v", err)
				}
				opened <- w
			}()
			select {
			case w := <-opened:
				if w != nil {
					defer func() { _ = w.Close() }()
				}
			case err := <-done:
				t.Fatalf("exited before reading the FIFO: %v", err)
			case <-time.After(10 * time.Second):
				_ = cmd.Process.Kill()
				t.Fatal("never opened the FIFO")
			}
			if err := cmd.Process.Signal(os.Interrupt); err != nil {
				t.Fatal(err)
			}
			waitExit(t, cmd, done, 2*time.Second, 130)
		})
	}
}

func TestSignalDuringE2ERunStopsHurlAndRemovesTempDir(t *testing.T) {
	bin := buildBinary(t)
	shop := filepath.Join(examplesDir(t), "shop.arazzo.yaml")
	for _, tt := range []struct {
		name     string
		sig      syscall.Signal
		wantCode int
	}{
		{"SIGTERM", syscall.SIGTERM, 143},
		{"SIGINT", syscall.SIGINT, 130},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pathDir, tmpDir := t.TempDir(), t.TempDir()
			pidFile := filepath.Join(t.TempDir(), "hurl.pid")
			// A fake hurl that records its pid and hangs.
			fake := "#!/bin/sh\necho $$ > " + pidFile + ".tmp && mv " + pidFile + ".tmp " + pidFile + "\nexec sleep 30\n"
			if err := os.WriteFile(filepath.Join(pathDir, "hurl"), []byte(fake), 0o700); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(bin, "test", "run", "e2e", shop, "--base-url", "http://127.0.0.1:1")
			cmd.Env = append(os.Environ(), "PATH="+pathDir+string(os.PathListSeparator)+os.Getenv("PATH"), "TMPDIR="+tmpDir)
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()

			var hurlPID int
			deadline := time.Now().Add(10 * time.Second)
			for hurlPID == 0 {
				if raw, err := os.ReadFile(pidFile); err == nil {
					hurlPID, _ = strconv.Atoi(strings.TrimSpace(string(raw)))
					continue
				}
				select {
				case err := <-done:
					t.Fatalf("exited before starting hurl: %v", err)
				default:
				}
				if time.Now().After(deadline) {
					_ = cmd.Process.Kill()
					t.Fatal("fake hurl never started")
				}
				time.Sleep(20 * time.Millisecond)
			}
			t.Cleanup(func() { _ = syscall.Kill(hurlPID, syscall.SIGKILL) })

			if err := cmd.Process.Signal(tt.sig); err != nil {
				t.Fatal(err)
			}
			waitExit(t, cmd, done, 3*time.Second, tt.wantCode)

			left, _ := filepath.Glob(filepath.Join(tmpDir, "arazzo-e2e-*"))
			if len(left) != 0 {
				t.Errorf("temp dirs left behind: %v", left)
			}
			// An orphan is reaped by init shortly after it dies.
			alive := true
			for range 50 {
				if syscall.Kill(hurlPID, 0) != nil {
					alive = false
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			if alive {
				t.Errorf("hurl (pid %d) still running after the CLI exited", hurlPID)
			}
		})
	}
}
