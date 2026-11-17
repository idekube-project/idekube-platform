package file

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

const (
	kekSize = 32
	// Group read stays allowed: a Kubernetes Secret volume read by a non-root process relies on fsGroup with mode 0440.
	forbiddenPerm = 0o037
	rotatedPerm   = 0o600
	ownerWriteBit = 0o200
)

type keySet struct {
	keks     map[uint64]cipher.AEAD
	versions []uint64
}

func (k keySet) current() uint64 {
	return k.versions[len(k.versions)-1]
}

func (k *keySet) add(version uint64, key []byte) error {
	aead, err := newKEK(key)
	if err != nil {
		return err
	}
	k.keks[version] = aead
	k.versions = append(k.versions, version)
	return nil
}

// readKeyFile checks the permissions on the opened file, so a swap between check and read cannot slip a looser file in.
// The caller clears the returned content, which holds key material.
func readKeyFile(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("file key provider: open key file: %w", err)
	}
	data, err := readOpenKeyFile(path, f)
	if closeErr := f.Close(); err == nil && closeErr != nil {
		err = fmt.Errorf("file key provider: close key file: %w", closeErr)
	}
	if err != nil {
		clear(data)
		return nil, err
	}
	return data, nil
}

func readOpenKeyFile(path string, f *os.File) ([]byte, error) {
	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("file key provider: stat key file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("file key provider: key file %s is not a regular file", path)
	}
	if perm := info.Mode().Perm(); perm&forbiddenPerm != 0 {
		return nil, fmt.Errorf("file key provider: key file %s has permissions %#o; others must have no access and the group may at most read it (for example 0600, 0640, 0400, 0440)", path, perm)
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return data, fmt.Errorf("file key provider: read key file: %w", err)
	}
	return data, nil
}

func loadKeyFile(path string) (keySet, error) {
	data, err := readKeyFile(path)
	if err != nil {
		return keySet{}, err
	}
	defer clear(data)
	return parseKeyFile(path, data)
}

// parseKeyFile never puts a line's content into an error: it may be key material.
func parseKeyFile(path string, data []byte) (keySet, error) {
	keys := keySet{keks: map[uint64]cipher.AEAD{}}
	firstLine := map[uint64]int{}
	for number, line := range strings.Split(string(data), "\n") {
		number++
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		versionText, encoded, found := strings.Cut(line, ":")
		if !found {
			return keySet{}, fmt.Errorf("file key provider: key file %s line %d: want <version>:<base64 key>", path, number)
		}
		version, err := parseVersion(versionText)
		if err != nil {
			return keySet{}, fmt.Errorf("file key provider: key file %s line %d: %w", path, number, err)
		}
		if first, ok := firstLine[version]; ok {
			return keySet{}, fmt.Errorf("file key provider: key file %s line %d repeats version %d of line %d", path, number, version, first)
		}
		key, err := base64.StdEncoding.Strict().DecodeString(encoded)
		if err != nil {
			return keySet{}, fmt.Errorf("file key provider: key file %s line %d: key is not valid standard base64", path, number)
		}
		if len(key) != kekSize {
			clear(key)
			return keySet{}, fmt.Errorf("file key provider: key file %s line %d: key is %d bytes, want %d", path, number, len(key), kekSize)
		}
		err = keys.add(version, key)
		clear(key)
		if err != nil {
			return keySet{}, err
		}
		firstLine[version] = number
	}
	if len(keys.versions) == 0 {
		return keySet{}, fmt.Errorf("file key provider: key file %s holds no keys", path)
	}
	slices.Sort(keys.versions)
	return keys, nil
}

func parseVersion(text string) (uint64, error) {
	version, err := strconv.ParseUint(text, 10, 64)
	if err != nil || version == 0 || strconv.FormatUint(version, 10) != text {
		return 0, errors.New("KEK version is not a positive decimal integer without leading zeros")
	}
	return version, nil
}

func formatVersion(version uint64) string {
	return strconv.FormatUint(version, 10)
}

func newKEK(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("file key provider: KEK cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("file key provider: KEK cipher: %w", err)
	}
	return aead, nil
}

var errReadOnly = errors.New("key file is read-only")

func isReadOnly(err error) bool {
	return errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EROFS)
}

// appendKey replaces the key file with its current content plus one line, through a temporary file and a rename, so
// readers never see a partial file. It returns only after the new content and the rename are durable.
func appendKey(path string, current []byte, version uint64, key []byte) error {
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return fmt.Errorf("file key provider: resolve key file: %w", err)
	}
	info, err := os.Stat(target)
	if err != nil {
		return fmt.Errorf("file key provider: stat key file: %w", err)
	}
	if info.Mode().Perm()&ownerWriteBit == 0 {
		return errReadOnly
	}
	content := make([]byte, 0, len(current)+base64.StdEncoding.EncodedLen(len(key))+len(formatVersion(version))+3)
	defer clear(content)
	content = append(content, current...)
	if len(content) > 0 && !bytes.HasSuffix(content, []byte("\n")) {
		content = append(content, '\n')
	}
	content = append(content, formatVersion(version)...)
	content = append(content, ':')
	content = base64.StdEncoding.AppendEncode(content, key)
	content = append(content, '\n')

	dir := filepath.Dir(target)
	temp, err := writeTemp(dir, "."+filepath.Base(target)+".rotate-*", content)
	if err != nil {
		return err
	}
	if err := os.Rename(temp, target); err != nil {
		return errors.Join(fmt.Errorf("file key provider: replace key file: %w", err), os.Remove(temp))
	}
	return syncDir(dir)
}

func writeTemp(dir, pattern string, content []byte) (string, error) {
	temp, err := os.CreateTemp(dir, pattern)
	if err != nil {
		if isReadOnly(err) {
			return "", errReadOnly
		}
		return "", fmt.Errorf("file key provider: create temporary key file: %w", err)
	}
	err = temp.Chmod(rotatedPerm)
	if err == nil {
		_, err = temp.Write(content)
	}
	if err == nil {
		err = temp.Sync()
	}
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", errors.Join(fmt.Errorf("file key provider: write temporary key file: %w", err), os.Remove(temp.Name()))
	}
	return temp.Name(), nil
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("file key provider: open key file directory: %w", err)
	}
	err = d.Sync()
	if closeErr := d.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("file key provider: sync key file directory: %w", err)
	}
	return nil
}
