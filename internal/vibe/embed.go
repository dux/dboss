package vibe

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io"
	"io/fs"
)

//go:embed static
var static embed.FS

func staticFS() fs.FS {
	sub, err := fs.Sub(static, "static")
	if err != nil {
		panic(err)
	}
	return sub
}

// assetStamp digests every file the panel loads, so its asset URLs change exactly when a file
// does. The assets are then cached for good: an edge like Cloudflare turns a short cache header
// into hours of browser cache, which kept a release's panel on the previous files.
func assetStamp(sources ...fs.FS) (string, error) {
	digest := sha256.New()
	for _, source := range sources {
		if source == nil {
			continue
		}
		err := fs.WalkDir(source, ".", func(name string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			data, err := fs.ReadFile(source, name)
			if err != nil {
				return err
			}
			_, _ = io.WriteString(digest, name+"\x00")
			_, _ = digest.Write(data)
			return nil
		})
		if err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(digest.Sum(nil))[:12], nil
}
