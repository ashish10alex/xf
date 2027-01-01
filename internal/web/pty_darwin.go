package web

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// getTermios is the request that reads a terminal's settings.
const getTermios = unix.TIOCGETA

// openPTY opens a new pseudo-terminal: the master xf keeps and the name
// of the terminal the shell gets.
func openPTY() (*os.File, string, error) {
	m, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, "", err
	}
	var name string
	var ierr error
	err = ptyControl(m, func(fd int) {
		if ierr = unix.IoctlSetInt(fd, unix.TIOCPTYGRANT, 0); ierr != nil {
			return
		}
		if ierr = unix.IoctlSetInt(fd, unix.TIOCPTYUNLK, 0); ierr != nil {
			return
		}
		buf := make([]byte, 128)
		if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), uintptr(unix.TIOCPTYGNAME), uintptr(unsafe.Pointer(&buf[0]))); e != 0 {
			ierr = e
			return
		}
		name = string(buf[:bytes.IndexByte(buf, 0)])
	})
	if err == nil {
		err = ierr
	}
	if err != nil {
		_ = m.Close()
		return nil, "", err
	}
	return m, name, nil
}

// procName is pid's command name, "" when it is gone. macOS names a
// process after its file with links resolved, which for a command kept as
// a link to its version's file (claude) is the version: what it was
// started as names that one.
func procName(pid int) string {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return ""
	}
	name := unix.ByteSliceToString(kp.Proc.P_comm[:])
	if versionName.MatchString(name) {
		if a := procArg0(pid); a != "" {
			return filepath.Base(a)
		}
	}
	return name
}

// versionName matches a file named after a version: 2.1.333.
var versionName = regexp.MustCompile(`^v?\d+(\.\d+)+`)

// procArg0 is what pid was started as, "" when it can't be read:
// kern.procargs2 is argc, the path, NULs to pad it, then the arguments.
func procArg0(pid int) string {
	buf, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil || len(buf) < 4 {
		return ""
	}
	_, rest, _ := bytes.Cut(buf[4:], []byte{0})
	arg0, _, _ := bytes.Cut(bytes.TrimLeft(rest, "\x00"), []byte{0})
	return string(arg0)
}
