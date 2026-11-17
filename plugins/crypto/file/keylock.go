package file

import (
	"errors"
	"os"
	"syscall"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const rotationLockSuffix = ".lock"

func lockRotation(target string) (*os.File, error) {
	lock, err := os.OpenFile(target+rotationLockSuffix, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, rotatedPerm)
	if err != nil {
		return nil, status.Errorf(codes.FailedPrecondition, "file key provider: open rotation lock: %v; %s", err, rotateHint)
	}
	info, err := lock.Stat()
	if err == nil && (!info.Mode().IsRegular() || info.Mode().Perm() != rotatedPerm) {
		err = errors.New("rotation lock must be a regular file with permissions 0600")
	}
	if err != nil {
		return nil, errors.Join(status.Errorf(codes.FailedPrecondition, "file key provider: inspect rotation lock: %v", err), lock.Close())
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		code := codes.FailedPrecondition
		if errors.Is(err, syscall.EWOULDBLOCK) {
			code = codes.Aborted
		}
		return nil, errors.Join(status.Errorf(code, "file key provider: lock rotation: %v", err), lock.Close())
	}
	return lock, nil
}
