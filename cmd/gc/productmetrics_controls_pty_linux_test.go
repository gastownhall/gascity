//go:build productmetrics_testhook && linux && !android

package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strconv"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

func openProductMetricsControlPTY() (output, terminal *os.File, returnErr error) {
	output, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("open PTY multiplexer: %w", err)
	}
	defer func() {
		if returnErr != nil {
			_ = output.Close()
		}
	}()

	var number uint32
	if err := productMetricsControlPTYIoctl(output, "TIOCGPTN", syscall.TIOCGPTN, uintptr(unsafe.Pointer(&number))); err != nil {
		return nil, nil, err
	}
	var locked int
	if err := productMetricsControlPTYIoctl(output, "TIOCSPTLCK", syscall.TIOCSPTLCK, uintptr(unsafe.Pointer(&locked))); err != nil {
		return nil, nil, err
	}
	terminal, err = openProductMetricsControlPTYPeer(output, number)
	if err != nil {
		return nil, nil, err
	}
	return output, terminal, nil
}

func productMetricsControlPTYIoctl(file *os.File, name string, command, pointer uintptr) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, file.Fd(), command, pointer)
	if errno != 0 {
		return fmt.Errorf("%s PTY ioctl: %w", name, errno)
	}
	return nil
}

// productMetricsControlPTYPeerUnsupported reports whether a TIOCGPTPEER errno
// means the kernel lacks the ioctl, so the path-based open is the fallback.
func productMetricsControlPTYPeerUnsupported(errno syscall.Errno) bool {
	return errno == syscall.ENOTTY || errno == syscall.EINVAL
}

// openProductMetricsControlPTYPeer returns the slave of master's pty. It asks
// the master for the slave with TIOCGPTPEER, which needs no /dev/pts path and
// so works where that path is not openable (nested sandboxes). Only a kernel
// without the ioctl falls back to opening /dev/pts/<number>.
func openProductMetricsControlPTYPeer(master *os.File, number uint32) (*os.File, error) {
	name := "/dev/pts/" + strconv.FormatUint(uint64(number), 10)
	fd, _, errno := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), unix.TIOCGPTPEER, uintptr(syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC))
	if errno == 0 {
		return os.NewFile(fd, name), nil
	}
	if !productMetricsControlPTYPeerUnsupported(errno) {
		return nil, fmt.Errorf("open PTY terminal: TIOCGPTPEER ioctl: %w", errno)
	}
	terminal, err := os.OpenFile(name, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, fmt.Errorf("open PTY terminal: %w", err)
	}
	return terminal, nil
}

func TestProductMetricsControlPTYPeer(t *testing.T) {
	t.Run("falls back to the path only on kernels without TIOCGPTPEER", func(t *testing.T) {
		for errno, want := range map[syscall.Errno]bool{
			syscall.ENOTTY: true,
			syscall.EINVAL: true,
			syscall.EACCES: false,
			syscall.EPERM:  false,
			syscall.EBADF:  false,
			syscall.EIO:    false,
		} {
			if got := productMetricsControlPTYPeerUnsupported(errno); got != want {
				t.Errorf("productMetricsControlPTYPeerUnsupported(%v) = %t, want %t", errno, got, want)
			}
		}
	})

	t.Run("peer ioctl returns the master's slave", func(t *testing.T) {
		master, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
		if err != nil {
			t.Fatalf("open PTY multiplexer: %v", err)
		}
		defer func() { _ = master.Close() }()
		var number uint32
		if err := productMetricsControlPTYIoctl(master, "TIOCGPTN", syscall.TIOCGPTN, uintptr(unsafe.Pointer(&number))); err != nil {
			t.Fatal(err)
		}
		var locked int
		if err := productMetricsControlPTYIoctl(master, "TIOCSPTLCK", syscall.TIOCSPTLCK, uintptr(unsafe.Pointer(&locked))); err != nil {
			t.Fatal(err)
		}
		terminal, err := openProductMetricsControlPTYPeer(master, number)
		if err != nil {
			t.Fatalf("open peer: %v", err)
		}
		defer func() { _ = terminal.Close() }()
		assertProductMetricsControlPTYRoundTrip(t, master, terminal)
	})

	t.Run("openProductMetricsControlPTY pairs output with terminal", func(t *testing.T) {
		output, terminal, err := openProductMetricsControlPTY()
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = output.Close() }()
		defer func() { _ = terminal.Close() }()
		assertProductMetricsControlPTYRoundTrip(t, output, terminal)
	})

	t.Run("peer ioctl answers from the master, not from the slave number", func(t *testing.T) {
		master, _ := newProductMetricsControlPTYMaster(t)
		if !productMetricsControlPTYPeerIoctlWorks(t, master) {
			t.Skip("kernel has no TIOCGPTPEER, so the slave path is the only way to the slave")
		}
		_, otherNumber := newProductMetricsControlPTYMaster(t)
		// otherNumber names the slave of a different pty. A helper that opened
		// /dev/pts/<number> would hand back that slave, whose output never
		// reaches master; one that asks master for its peer hands back its own.
		terminal, err := openProductMetricsControlPTYPeer(master, otherNumber)
		if err != nil {
			t.Fatalf("open peer: %v", err)
		}
		defer func() { _ = terminal.Close() }()
		assertProductMetricsControlPTYRoundTrip(t, master, terminal)
	})

	t.Run("peer descriptor is close-on-exec", func(t *testing.T) {
		master, number := newProductMetricsControlPTYMaster(t)
		if !productMetricsControlPTYPeerIoctlWorks(t, master) {
			t.Skip("kernel has no TIOCGPTPEER; the path fallback opens with close-on-exec")
		}
		terminal, err := openProductMetricsControlPTYPeer(master, number)
		if err != nil {
			t.Fatalf("open peer: %v", err)
		}
		defer func() { _ = terminal.Close() }()
		// An inheritable slave reaches every child exec'd meanwhile and can hold
		// the master open past Wait, so the reader never sees EIO.
		flags, err := unix.FcntlInt(terminal.Fd(), unix.F_GETFD, 0)
		if err != nil {
			t.Fatalf("F_GETFD on peer: %v", err)
		}
		if flags&unix.FD_CLOEXEC == 0 {
			t.Fatalf("peer descriptor flags = %#x, want FD_CLOEXEC set", flags)
		}
	})

	t.Run("falls back to the slave path when the master cannot answer TIOCGPTPEER", func(t *testing.T) {
		reader, writer, err := os.Pipe()
		if err != nil {
			t.Fatalf("open pipe: %v", err)
		}
		defer func() { _ = reader.Close() }()
		defer func() { _ = writer.Close() }()
		// A pipe answers TIOCGPTPEER with ENOTTY, as a kernel without the
		// ioctl does. No pty has this number, so the path open that follows
		// ends in ENOENT, not in the ioctl's ENOTTY.
		terminal, err := openProductMetricsControlPTYPeer(reader, ^uint32(0))
		if err == nil {
			_ = terminal.Close()
			t.Fatal("open peer succeeded, want the slave path open to fail")
		}
		if !errors.Is(err, syscall.ENOENT) {
			t.Fatalf("open peer error = %v, want the slave path open to fail with ENOENT", err)
		}
	})

	t.Run("reports any other TIOCGPTPEER failure instead of opening the path", func(t *testing.T) {
		_, number := newProductMetricsControlPTYMaster(t)
		reader, writer, err := os.Pipe()
		if err != nil {
			t.Fatalf("open pipe: %v", err)
		}
		_ = reader.Close()
		_ = writer.Close()
		// A closed file has no descriptor, so the ioctl fails with EBADF, which
		// says nothing about the kernel. number is the live pty's slave: where
		// /dev/pts is openable a helper that fell back would succeed, and where
		// it is not it would fail with EACCES, neither of them EBADF.
		terminal, err := openProductMetricsControlPTYPeer(reader, number)
		if err == nil {
			_ = terminal.Close()
			t.Fatal("open peer succeeded, want the TIOCGPTPEER failure")
		}
		if !errors.Is(err, syscall.EBADF) {
			t.Fatalf("open peer error = %v, want EBADF from TIOCGPTPEER", err)
		}
	})
}

// assertProductMetricsControlPTYRoundTrip writes a line to terminal and reads
// it back from output, proving the two are one pty pair.
func assertProductMetricsControlPTYRoundTrip(t *testing.T, output, terminal *os.File) {
	t.Helper()
	const line = "pty-peer-round-trip"
	if _, err := terminal.WriteString(line + "\n"); err != nil {
		t.Fatalf("write terminal: %v", err)
	}
	got := make(chan []byte, 1)
	go func() {
		var seen []byte
		buf := make([]byte, 256)
		for !bytes.Contains(seen, []byte(line)) {
			n, err := output.Read(buf)
			seen = append(seen, buf[:n]...)
			if err != nil {
				break
			}
		}
		got <- seen
	}()
	select {
	case seen := <-got:
		if !bytes.Contains(seen, []byte(line)) {
			t.Fatalf("output read %q, want it to contain %q", seen, line)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out reading %q back from output", line)
	}
}

// newProductMetricsControlPTYMaster opens a pty master, unlocks its slave and
// returns the master with the slave's number. The master is closed when the
// test ends.
func newProductMetricsControlPTYMaster(t *testing.T) (*os.File, uint32) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Fatalf("open PTY multiplexer: %v", err)
	}
	t.Cleanup(func() { _ = master.Close() })
	var number uint32
	if err := productMetricsControlPTYIoctl(master, "TIOCGPTN", syscall.TIOCGPTN, uintptr(unsafe.Pointer(&number))); err != nil {
		t.Fatal(err)
	}
	var locked int
	if err := productMetricsControlPTYIoctl(master, "TIOCSPTLCK", syscall.TIOCSPTLCK, uintptr(unsafe.Pointer(&locked))); err != nil {
		t.Fatal(err)
	}
	return master, number
}

// productMetricsControlPTYPeerIoctlWorks reports whether the kernel answers
// TIOCGPTPEER on master. Any other failure of the ioctl ends the test.
func productMetricsControlPTYPeerIoctlWorks(t *testing.T, master *os.File) bool {
	t.Helper()
	fd, _, errno := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), unix.TIOCGPTPEER, uintptr(syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC))
	switch {
	case errno == 0:
		_ = syscall.Close(int(fd))
		return true
	case productMetricsControlPTYPeerUnsupported(errno):
		return false
	default:
		t.Fatalf("TIOCGPTPEER probe: %v", errno)
		return false
	}
}
