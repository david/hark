package main

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"time"
)

type file struct {
	name string
	mode int64
	data []byte
}

// pack gives every entry the commit's time and no owner, so the same commit packs to the same bytes.
func pack(path, top string, files []file, modTime time.Time) (sum string, size int64, err error) {
	out, err := os.Create(path)
	if err != nil {
		return "", 0, err
	}
	defer out.Close()
	hash := sha256.New()
	zip, err := gzip.NewWriterLevel(io.MultiWriter(out, hash), gzip.BestCompression)
	if err != nil {
		return "", 0, err
	}
	archive := tar.NewWriter(zip)
	for _, f := range files {
		header := &tar.Header{Typeflag: tar.TypeReg, Name: top + "/" + f.name, Mode: f.mode, Size: int64(len(f.data)), ModTime: modTime}
		if err := archive.WriteHeader(header); err != nil {
			return "", 0, err
		}
		if _, err := archive.Write(f.data); err != nil {
			return "", 0, err
		}
	}
	if err := archive.Close(); err != nil {
		return "", 0, err
	}
	if err := zip.Close(); err != nil {
		return "", 0, err
	}
	info, err := out.Stat()
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(hash.Sum(nil)), info.Size(), out.Close()
}
