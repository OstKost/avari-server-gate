//go:build !linux

package service

import "errors"

func setCascadeSocketMark(fd, mark int) error {
	return errors.New("SO_MARK socket routing is available only on Linux")
}
