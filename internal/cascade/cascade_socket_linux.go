//go:build linux

package service

import "syscall"

func setCascadeSocketMark(fd, mark int) error {
	return syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_MARK, mark)
}
