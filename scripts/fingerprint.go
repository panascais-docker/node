package main

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/panascais-docker/toolkit"
)

const fingerprintAnnotation = "net.panascais.docker.node.fingerprint"

func lineFingerprint(build build) (string, error) {
	values := map[string]string{
		"image":   build.image,
		"names":   strings.Join(build.names, " "),
		"pnpm":    build.pnpm,
		"variant": build.variant.name,
		"version": build.version,
	}
	maps.Copy(values, build.builders)

	err := filepath.WalkDir(build.line, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}

		if strings.HasPrefix(entry.Name(), "Dockerfile.") && entry.Name() != "Dockerfile."+build.variant.name {
			return nil
		}

		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}

		sum := sha256.Sum256(content)
		values["file:"+filepath.ToSlash(path)] = hex.EncodeToString(sum[:])

		return nil
	})

	return toolkit.Fingerprint(values), err
}
