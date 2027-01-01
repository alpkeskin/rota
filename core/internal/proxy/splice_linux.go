//go:build linux

package proxy

import (
	"net"
	"syscall"

	"golang.org/x/sys/unix"
)

// trySplice attempts zero-copy transfer using Linux splice(2) syscall.
// Returns (true, bytes written to dst, err) if splice was used, (false, 0, nil)
// if caller should fall back to io.Copy (e.g. non-TCP connections). onRead is
// called with the size of every chunk before it is written to dst.
func trySplice(dst, src net.Conn, onRead func(int64)) (bool, int64, error) {
	// Both connections must be raw TCP to get file descriptors.
	srcTCP, ok := src.(*net.TCPConn)
	if !ok {
		return false, 0, nil
	}
	dstTCP, ok := dst.(*net.TCPConn)
	if !ok {
		return false, 0, nil
	}

	// Get raw file descriptors via SyscallConn (no dup, keeps non-blocking mode).
	srcRC, err := srcTCP.SyscallConn()
	if err != nil {
		return false, 0, nil
	}
	dstRC, err := dstTCP.SyscallConn()
	if err != nil {
		return false, 0, nil
	}

	// Create a kernel pipe as the intermediate buffer for splice.
	pipeFDs := make([]int, 2)
	if err := unix.Pipe2(pipeFDs, unix.O_NONBLOCK|unix.O_CLOEXEC); err != nil {
		return false, 0, nil
	}
	pipeR := pipeFDs[0]
	pipeW := pipeFDs[1]
	defer unix.Close(pipeR)
	defer unix.Close(pipeW)

	// Increase pipe buffer to 64KB for better throughput.
	// Use raw IoctlSetInt instead of Fcntl which may not be available on all archs.
	unix.IoctlSetInt(pipeR, unix.F_SETPIPE_SZ, 65536) //nolint:errcheck

	n, err := splicePump(srcRC, dstRC, pipeR, pipeW, onRead)
	return true, n, err
}

// splicePump moves data: src → pipeW → pipeR → dst using splice(2).
// Runs until src returns EOF (n==0) or an error occurs. Returns the bytes
// written to dst; an error is a *copyError saying whether the src read or the
// dst write failed.
func splicePump(src, dst syscall.RawConn, pipeR, pipeW int, onRead func(int64)) (int64, error) {
	var total int64
	for {
		// Move data from src socket into the pipe write end. The pipe is empty
		// here, so EAGAIN can only mean that src has nothing to read.
		n, err := spliceWait(src.Read, func(fd int) (int64, error) { return spliceOnce(fd, pipeW, 65536) })
		if err != nil {
			return total, &copyError{err: err}
		}
		if n == 0 {
			return total, nil // EOF — src closed
		}
		onRead(n)

		// Drain the pipe into the dst socket.
		for n > 0 {
			w, err := spliceWait(dst.Write, func(fd int) (int64, error) { return spliceOnce(pipeR, fd, int(n)) })
			if err != nil {
				return total, &copyError{write: true, err: err}
			}
			n -= w
			total += w
		}
	}
}

// spliceWait runs op on the connection's descriptor until it does not return
// EAGAIN. wait is RawConn.Read or RawConn.Write: between attempts it parks the
// goroutine in the runtime's poller. A poll(2) here would hold an OS thread for
// as long as the tunnel is idle, and Go aborts the process at 10000 threads.
func spliceWait(wait func(func(uintptr) bool) error, op func(fd int) (int64, error)) (n int64, err error) {
	waitErr := wait(func(fd uintptr) bool {
		n, err = op(int(fd))
		return err != unix.EAGAIN
	})
	if waitErr != nil {
		return 0, waitErr
	}
	return n, err
}

func spliceOnce(from, to, size int) (int64, error) {
	for {
		n, err := unix.Splice(from, nil, to, nil, size, unix.SPLICE_F_MOVE|unix.SPLICE_F_NONBLOCK)
		if err != unix.EINTR {
			return n, err
		}
	}
}
