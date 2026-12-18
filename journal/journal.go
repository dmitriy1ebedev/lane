//go:build linux || darwin

// Package journal appends durable JSON lines with a bounded active file and
// one backup. Both file data and directory entries are synced before return.
// Callers supply a path inside a directory they control.
package journal

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

const MaxBytes int64 = 10_000_000 // active + one backup <= 20 MB

func openRegular(path string, flags int) (*os.File, error) {
	fd, err := syscall.Open(path, flags|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		f.Close()
		return nil, fmt.Errorf("journal must be a regular file: %s", path)
	}
	return f, nil
}

func mkdirDurable(path string) error {
	info, err := os.Stat(path)
	if err == nil {
		if !info.IsDir() {
			return fmt.Errorf("journal parent is not a directory: %s", path)
		}
		return nil
	}
	if !os.IsNotExist(err) {
		return err
	}
	parent := filepath.Dir(path)
	if err := mkdirDurable(parent); err != nil {
		return err
	}
	if err := os.Mkdir(path, 0750); err != nil && !os.IsExist(err) {
		return err
	}
	dir, err := os.Open(parent)
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}

// Append is synchronous for every event, including errors and state changes.
// maxBytes is injectable for tests; production cannot exceed the disk budget.
func Append(path string, record any, maxBytes int64) error {
	if maxBytes <= 0 || maxBytes > MaxBytes {
		return errors.New("invalid journal size limit")
	}
	line, err := json.Marshal(record)
	if err != nil {
		return err
	}
	line = append(line, '\n')
	if int64(len(line)) > maxBytes {
		return errors.New("journal record exceeds size limit")
	}
	if err := mkdirDurable(filepath.Dir(path)); err != nil {
		return err
	}
	lock, err := openRegular(path+".lock", syscall.O_CREAT|syscall.O_RDWR)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	f, err := openRegular(path, syscall.O_CREAT|syscall.O_RDWR|syscall.O_APPEND)
	if err != nil {
		return err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	if fi.Size()+int64(len(line)) > maxBytes {
		// Sync the outgoing file before replacing its directory entry.
		if err = f.Sync(); err != nil {
			f.Close()
			return err
		}
		if err = f.Close(); err != nil {
			return err
		}
		if err = os.Rename(path, path+".1"); err != nil {
			return err
		}
		f, err = openRegular(path, syscall.O_CREAT|syscall.O_RDWR|syscall.O_APPEND)
		if err != nil {
			return err
		}
	}
	defer f.Close()
	// A power cut can leave a partial last record; remove only that fragment.
	data := make([]byte, 1)
	if fi, err = f.Stat(); err != nil {
		return err
	}
	if fi.Size() > 0 {
		if _, err = f.ReadAt(data, fi.Size()-1); err != nil {
			return err
		}
		if data[0] != '\n' {
			size := fi.Size()
			buf := make([]byte, min(size, 64*1024))
			end := size
			for end > 0 {
				n := min(int64(len(buf)), end)
				start := end - n
				if _, err = f.ReadAt(buf[:n], start); err != nil {
					return err
				}
				if i := bytes.LastIndexByte(buf[:n], '\n'); i >= 0 {
					size = start + int64(i) + 1
					break
				}
				end = start
				size = end
			}
			if err = f.Truncate(size); err != nil {
				return err
			}
		}
	}
	if _, err = f.Write(line); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}
