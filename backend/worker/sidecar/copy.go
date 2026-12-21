package sidecar

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"slices"
	"syscall"
	"time"
)

// Copy copies the tree at from into to, a volume a clone fills: directories,
// regular files and symbolic links, with their modes and times; anything
// else, e.g. a socket or FIFO, has no place in a copy and is left out. Run
// again after it stopped half-way, it copies everything again. The root of to
// is left as its storage made it, often owned by someone else.
//
// Both sides are confined to os.OpenRoot to prevent symlink TOCTOU escapes on
// shared RWX source volumes, and restrictive directory modes (e.g. 0555) are
// applied post-order after children are copied so non-root clones succeed.
func Copy(from, to string) error {
	srcRoot, err := os.OpenRoot(from)
	if err != nil {
		return err
	}
	defer func() { _ = srcRoot.Close() }()
	dstRoot, err := os.OpenRoot(to)
	if err != nil {
		return err
	}
	defer func() { _ = dstRoot.Close() }()

	type dirStamp struct {
		rel     string
		mode    fs.FileMode
		modTime time.Time
	}
	var dirs []dirStamp

	err = fs.WalkDir(srcRoot.FS(), ".", func(rel string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// The root is the volume's own, of whoever made its storage.
		if rel == "." {
			return nil
		}
		info, err := srcRoot.Lstat(rel)
		if err != nil {
			return err
		}
		switch mode := info.Mode(); {
		case mode.IsDir():
			if err := dstRoot.MkdirAll(rel, mode.Perm()|0o700); err != nil {
				return err
			}
			// Ensure pre-existing read-only directories from a prior partial or
			// repeated copy are writable while children are copied.
			if err := dstRoot.Chmod(rel, mode.Perm()|0o700); err != nil {
				return err
			}
			dirs = append(dirs, dirStamp{rel: rel, mode: mode.Perm(), modTime: info.ModTime()})
			return nil
		case mode&fs.ModeSymlink != 0:
			link, err := srcRoot.Readlink(rel)
			if err != nil {
				return err
			}
			if err := dstRoot.Remove(rel); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			return dstRoot.Symlink(link, rel)
		case mode.IsRegular():
			if err := copyFileInRoots(srcRoot, dstRoot, rel, mode.Perm()); err != nil {
				return err
			}
			if err := dstRoot.Chmod(rel, mode.Perm()); err != nil {
				return err
			}
			return dstRoot.Chtimes(rel, info.ModTime(), info.ModTime())
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, d := range slices.Backward(dirs) {
		if err := dstRoot.Chmod(d.rel, d.mode); err != nil {
			return err
		}
		if err := dstRoot.Chtimes(d.rel, d.modTime, d.modTime); err != nil {
			return err
		}
	}
	return nil
}

func copyFileInRoots(srcRoot, dstRoot *os.Root, rel string, perm fs.FileMode) (err error) {
	in, _, err := openRegularInRoot(srcRoot, rel, os.O_RDONLY)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := replaceFile(dstRoot, rel, perm)
	if err != nil {
		return err
	}
	defer func() {
		if closed := out.Close(); err == nil {
			err = closed
		}
	}()
	_, err = io.Copy(out, in)
	return err
}

// A retry can encounter a read-only file or a link. Unlink it and require
// exclusive creation so a concurrent replacement can never be followed.
func replaceFile(root *os.Root, name string, perm fs.FileMode) (*os.File, error) {
	if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, perm|0o200)
}
