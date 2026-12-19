package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const runtimeCaptureLimit = 16 << 20

func runtimeCapture(ctx context.Context, c client, origin string) ([]byte, string, image.Config, error) {
	blob, err := runtimeRequest(ctx, c, origin, http.MethodGet, "/api/screenshot/raw", runtimeCaptureLimit, false)
	if err != nil {
		return nil, "", image.Config{}, err
	}
	im, name, err := image.DecodeConfig(bytes.NewReader(blob))
	if err != nil || (name != "png" && name != "jpeg") || im.Width <= 0 || im.Height <= 0 ||
		im.Width > 8192 || im.Height > 8192 || im.Width*im.Height > 16000000 {
		return nil, "", image.Config{}, errors.New("invalid screenshot header or dimensions")
	}
	if _, _, err := image.Decode(bytes.NewReader(blob)); err != nil {
		return nil, "", image.Config{}, fmt.Errorf("invalid screenshot: %w", err)
	}
	return blob, name, im, nil
}

func runtimeWriteCapture(path string, blob []byte, ifChanged bool) (bool, error) {
	if ifChanged {
		info, err := os.Lstat(path)
		if err == nil {
			if !info.Mode().IsRegular() {
				return false, errors.New("screenshot destination must be a regular file")
			}
			if info.Size() == int64(len(blob)) {
				previous, err := runtimeReadBounded(path, runtimeCaptureLimit)
				if err != nil {
					return false, err
				}
				if bytes.Equal(previous, blob) {
					return true, nil
				}
			}
			tmp, err := os.CreateTemp(filepath.Dir(path), ".mdev-shot-*")
			if err != nil {
				return false, err
			}
			defer os.Remove(tmp.Name())
			if err := runtimeWriteAndClose(tmp, blob); err != nil {
				return false, err
			}
			return false, os.Rename(tmp.Name(), path)
		}
		if !os.IsNotExist(err) {
			return false, err
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return false, err
	}
	if err := runtimeWriteAndClose(f, blob); err != nil {
		os.Remove(path)
		return false, err
	}
	return false, nil
}

func runtimeWriteAndClose(f *os.File, blob []byte) error {
	_, err := f.Write(blob)
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	return err
}

func runtimeLogLines(path string) ([]string, error) {
	const limit = 8 << 20
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("log must be a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || !os.SameFile(info, st) {
		return nil, errors.New("log changed during open")
	}
	start := st.Size() - limit
	truncated := start > 0
	if truncated {
		if _, err := f.Seek(start-1, io.SeekStart); err != nil {
			return nil, err
		}
		var prev [1]byte
		if _, err := io.ReadFull(f, prev[:]); err != nil {
			return nil, err
		}
		truncated = prev[0] != '\n'
	}
	b, err := io.ReadAll(io.LimitReader(f, limit))
	if err != nil {
		return nil, err
	}
	if truncated {
		_, tail, _ := bytes.Cut(b, []byte{'\n'})
		b = tail
	}
	if len(b) == 0 {
		return nil, nil
	}
	return strings.Split(strings.TrimRight(string(b), "\r\n"), "\n"), nil
}
