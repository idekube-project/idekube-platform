package sidecar

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/klauspost/compress/zstd"
)

// A volume moves to the object store as a tar stream compressed with zstd,
// cut into parts small enough to hold in memory and to put each with one
// request; the manifest, written last, says how many there are, so that an
// archive whose writing stopped half-way is never read as whole.

// PartSize is the most a part of a transfer holds.
const (
	PartSize = 32 << 20
	// Default archive-bomb caps when a volume quota is not supplied.
	defaultMaxUnpackBytes   int64 = 256 << 30
	defaultMaxUnpackEntries       = 1_000_000
	maxZstdDecoderWindow          = 128 << 20
	// Maximum decompressed tar zero-block trailer drained after tar EOF.
	maxTarTrailerBytes int64 = 64 << 10
)

// Manifest is the last object of a transfer.
type Manifest struct {
	Parts int   `json:"parts"`
	Bytes int64 `json:"bytes"`
}

// Where asks where an object of the transfer is, for a while: "manifest"
// or "part-00000" and on.
type Where func(ctx context.Context, object string) (string, error)

func partName(i int) string { return fmt.Sprintf("part-%05d", i) }

// TransferOut writes the tree at dir to the object store, through where.
func TransferOut(ctx context.Context, dir string, where Where, client *http.Client) error {
	return transferOut(ctx, dir, where, client, PartSize)
}

func transferOut(ctx context.Context, dir string, where Where, client *http.Client, partSize int) error {
	r, w := io.Pipe()
	go func() {
		_ = w.CloseWithError(pack(dir, w))
	}()
	defer func() { _ = r.Close() }()
	buf := make([]byte, partSize)
	manifest := Manifest{}
	for {
		n, err := io.ReadFull(r, buf)
		if n > 0 {
			if err := put(ctx, where, client, partName(manifest.Parts), buf[:n]); err != nil {
				return err
			}
			manifest.Parts++
			manifest.Bytes += int64(n)
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			break
		}
		if err != nil {
			return err
		}
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	return put(ctx, where, client, "manifest", raw)
}

// pack writes the tree at dir as a compressed tar: directories, regular
// files and symbolic links, with their modes, owners and times. A file it
// cannot read fails it: an archive is whole or nothing.
func pack(dir string, out io.Writer) error {
	z, err := zstd.NewWriter(out, zstd.WithEncoderLevel(zstd.SpeedDefault), zstd.WithEncoderConcurrency(2))
	if err != nil {
		return err
	}
	t := tar.NewWriter(z)
	err = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil || rel == "." {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		mode := info.Mode()
		if !mode.IsDir() && !mode.IsRegular() && mode&fs.ModeSymlink == 0 {
			return nil
		}
		link := ""
		if mode&fs.ModeSymlink != 0 {
			if link, err = os.Readlink(path); err != nil {
				return err
			}
		}
		header, err := tar.FileInfoHeader(info, link)
		if err != nil {
			return err
		}
		header.Name = filepath.ToSlash(rel)
		if mode.IsDir() {
			header.Name += "/"
		}
		if err := t.WriteHeader(header); err != nil {
			return err
		}
		if !mode.IsRegular() {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		_, err = io.Copy(t, f)
		return err
	})
	if err != nil {
		_ = z.Close()
		return err
	}
	if err := t.Close(); err != nil {
		_ = z.Close()
		return err
	}
	return z.Close()
}

func put(ctx context.Context, where Where, client *http.Client, object string, body []byte) error {
	url, err := where(ctx, object)
	if err != nil {
		return err
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPut, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	r.ContentLength = int64(len(body))
	response, err := client.Do(r)
	if err != nil {
		return fmt.Errorf("putting %s: %w", object, unwrapURL(err))
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode/100 != 2 {
		said, _ := io.ReadAll(io.LimitReader(response.Body, 512))
		return fmt.Errorf("putting %s: %s %s", object, response.Status, strings.TrimSpace(string(said)))
	}
	// Drain any 2xx response body so the transport reuses keep-alive connections.
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
	return nil
}

func get(ctx context.Context, where Where, client *http.Client, object string) (io.ReadCloser, error) {
	url, err := where(ctx, object)
	if err != nil {
		return nil, err
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	response, err := client.Do(r)
	if err != nil {
		return nil, fmt.Errorf("getting %s: %w", object, unwrapURL(err))
	}
	if response.StatusCode != http.StatusOK {
		_ = response.Body.Close()
		return nil, fmt.Errorf("getting %s: %s", object, response.Status)
	}
	return response.Body, nil
}

// unwrapURL drops the URL an error repeats, which is signed.
func unwrapURL(err error) error {
	if u, ok := errors.AsType[*url.Error](err); ok {
		return u.Err
	}
	return err
}

// TransferIn reads a transfer's archive back into dir, which holds nothing
// of it yet; run again after it stopped half-way, it writes it all again.
func TransferIn(ctx context.Context, dir string, where Where, client *http.Client) error {
	return TransferInWithLimits(ctx, dir, where, client, defaultMaxUnpackBytes, defaultMaxUnpackEntries)
}

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// TransferInWithLimits reads a transfer's archive back into dir, enforcing
// upper bounds on total extracted bytes and entry count to prevent archive bombs,
// and verifying manifest completeness and stream EOF before returning success.
func TransferInWithLimits(ctx context.Context, dir string, where Where, client *http.Client, maxBytes int64, maxEntries int) error {
	if maxBytes <= 0 {
		maxBytes = defaultMaxUnpackBytes
	}
	if maxEntries <= 0 {
		maxEntries = defaultMaxUnpackEntries
	}
	body, err := get(ctx, where, client, "manifest")
	if err != nil {
		return err
	}
	var manifest Manifest
	err = json.NewDecoder(io.LimitReader(body, 1<<16)).Decode(&manifest)
	_ = body.Close()
	if err != nil {
		return fmt.Errorf("reading the manifest: %w", err)
	}
	if manifest.Parts <= 0 {
		return fmt.Errorf("invalid manifest: parts must be positive (got %d)", manifest.Parts)
	}
	if manifest.Bytes <= 0 {
		return fmt.Errorf("invalid manifest: bytes must be positive (got %d)", manifest.Bytes)
	}

	feedCtx, cancelFeed := context.WithCancel(ctx)
	defer cancelFeed()

	r, w := io.Pipe()
	feederErr := make(chan error, 1)
	go func() {
		var written int64
		for i := range manifest.Parts {
			part, err := get(feedCtx, where, client, partName(i))
			if err != nil {
				_ = w.CloseWithError(err)
				feederErr <- err
				return
			}
			remaining := manifest.Bytes - written
			n, err := io.Copy(w, io.LimitReader(part, remaining+1))
			_ = part.Close()
			written += n
			if err != nil {
				_ = w.CloseWithError(err)
				feederErr <- err
				return
			}
			if written > manifest.Bytes {
				err = fmt.Errorf("archive exceeds manifest size (%d bytes)", manifest.Bytes)
				_ = w.CloseWithError(err)
				feederErr <- err
				return
			}
		}
		if written != manifest.Bytes {
			err := fmt.Errorf("archive size mismatch: got %d compressed bytes, manifest expects %d", written, manifest.Bytes)
			_ = w.CloseWithError(err)
			feederErr <- err
			return
		}
		_ = w.Close()
		feederErr <- nil
	}()

	cr := &countingReader{r: r}
	unpackErr := unpackLimited(cr, dir, maxBytes, maxEntries)
	cancelFeed()
	_ = r.Close()
	feedErr := <-feederErr

	if unpackErr != nil {
		return unpackErr
	}
	if feedErr != nil {
		return feedErr
	}
	if cr.n != manifest.Bytes {
		return fmt.Errorf("archive byte count mismatch: consumed %d compressed bytes, manifest expects %d", cr.n, manifest.Bytes)
	}
	return nil
}

// unpack writes a compressed tar into dir, never outside it, whatever its
// names and links say.
func unpack(in io.Reader, dir string) error {
	return unpackLimited(in, dir, defaultMaxUnpackBytes, defaultMaxUnpackEntries)
}

func unpackLimited(in io.Reader, dir string, maxBytes int64, maxEntries int) error {
	// Hide optional methods like Bytes() (e.g. *bytes.Buffer) so zstd always
	// consumes in through Read and advances it to EOF.
	z, err := zstd.NewReader(struct{ io.Reader }{in}, zstd.WithDecoderConcurrency(2), zstd.WithDecoderMaxWindow(maxZstdDecoderWindow))
	if err != nil {
		return err
	}
	defer z.Close()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	t := tar.NewReader(z)
	type stamped struct {
		name   string
		header *tar.Header
	}
	// Directories take their times once what they hold is written.
	var dirs []stamped
	var totalBytes int64
	entries := 0
	for {
		header, err := t.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		entries++
		if maxEntries > 0 && entries > maxEntries {
			return fmt.Errorf("archive exceeds maximum entry count (%d)", maxEntries)
		}
		name := filepath.Clean(filepath.FromSlash(header.Name))
		mode := fs.FileMode(header.Mode).Perm()
		switch header.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(name, mode|0o700); err != nil {
				return err
			}
			if err := root.Chmod(name, mode|0o700); err != nil {
				return err
			}
			dirs = append(dirs, stamped{name, header})
		case tar.TypeSymlink:
			if err := root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
				return err
			}
			if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			if err := root.Symlink(header.Linkname, name); err != nil {
				return err
			}
		case tar.TypeReg:
			if header.Size < 0 {
				return fmt.Errorf("archive entry %q has negative size", header.Name)
			}
			if maxBytes > 0 && header.Size > maxBytes-totalBytes {
				return fmt.Errorf("archive exceeds maximum extracted size (%d bytes)", maxBytes)
			}
			if err := root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
				return err
			}
			f, err := replaceFile(root, name, mode)
			if err != nil {
				return err
			}
			var n int64
			if maxBytes > 0 {
				remaining := maxBytes - totalBytes
				n, err = io.Copy(f, io.LimitReader(t, remaining+1))
				if err == nil && n > remaining {
					err = fmt.Errorf("archive exceeds maximum extracted size (%d bytes)", maxBytes)
				}
			} else {
				n, err = io.Copy(f, t)
			}
			totalBytes += n
			if closed := f.Close(); err == nil {
				err = closed
			}
			if err != nil {
				return err
			}
			if err := root.Chmod(name, mode); err != nil {
				return err
			}
			if err := root.Chtimes(name, header.ModTime, header.ModTime); err != nil {
				return err
			}
		}
		// Whoever owned it owns it again where that may be done.
		_ = root.Lchown(name, header.Uid, header.Gid)
	}
	// Drain remaining tar end-of-archive zero padding and verify zstd reaches
	// clean EOF (validating the zstd frame checksum and surfacing truncation).
	drained, err := io.Copy(io.Discard, io.LimitReader(z, maxTarTrailerBytes+1))
	if err != nil {
		return fmt.Errorf("verifying archive stream end: %w", err)
	}
	if drained > maxTarTrailerBytes {
		return errors.New("unexpected trailing data after tar end-of-archive")
	}
	// Ensure the underlying compressed stream itself reached EOF cleanly.
	var tail [1]byte
	if n, err := in.Read(tail[:]); n > 0 {
		return errors.New("unexpected trailing bytes after compressed archive")
	} else if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("verifying compressed stream end: %w", err)
	}
	for _, d := range slices.Backward(dirs) {
		if err := root.Chmod(d.name, fs.FileMode(d.header.Mode).Perm()); err != nil {
			return err
		}
		if err := root.Chtimes(d.name, d.header.ModTime, d.header.ModTime); err != nil {
			return err
		}
	}
	return nil
}
