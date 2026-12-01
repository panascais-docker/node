package main

import (
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"

	"github.com/panascais-docker/toolkit"
)

const (
	aliasesFile  = "configuration/aliases.json"
	buildersFile = "configuration/builders.json"
	digestsFile  = "configuration/digests.json"
	pnpmFile     = "configuration/pnpm.json"
	versionsFile = "configuration/versions.json"
	library      = "docker.io/library/"
	repository   = library + "node"
)

var linePattern = regexp.MustCompile(`^\d+$`)

// variant is an image flavor built per line. upstream is the suffix of the node image tag it builds from.
type variant struct {
	name     string
	upstream string
}

// variants lists the image flavors. The first one is the default and also owns the unsuffixed tags.
var variants = []variant{{name: "alpine", upstream: "alpine"}, {name: "debian", upstream: "slim"}}

type pins struct {
	aliases  toolkit.Configuration
	builders toolkit.Configuration
	digests  toolkit.Configuration
	pnpm     toolkit.Configuration
	versions toolkit.Configuration
}

func readPins() (pins, error) {
	var value pins
	for path, target := range map[string]*toolkit.Configuration{
		aliasesFile:  &value.aliases,
		buildersFile: &value.builders,
		digestsFile:  &value.digests,
		pnpmFile:     &value.pnpm,
		versionsFile: &value.versions,
	} {
		content, err := toolkit.ReadConfiguration[string](path)
		if err != nil {
			return pins{}, err
		}

		*target = content
	}

	return value, nil
}

func writePins(before, after pins) error {
	for path, values := range map[string][2]toolkit.Configuration{
		aliasesFile:  {before.aliases, after.aliases},
		buildersFile: {before.builders, after.builders},
		digestsFile:  {before.digests, after.digests},
		pnpmFile:     {before.pnpm, after.pnpm},
		versionsFile: {before.versions, after.versions},
	} {
		if maps.Equal(values[0], values[1]) {
			continue
		}

		if err := toolkit.WriteConfiguration(path, values[1]); err != nil {
			return err
		}
	}

	return nil
}

func readLines() ([]string, error) {
	entries, err := os.ReadDir(".")
	if err != nil {
		return nil, err
	}

	var lines []string
	for _, entry := range entries {
		if !entry.IsDir() || !linePattern.MatchString(entry.Name()) {
			continue
		}

		if _, err := os.Stat(filepath.Join(entry.Name(), "Dockerfile."+variants[0].name)); err == nil {
			lines = append(lines, entry.Name())
		}
	}

	slices.SortFunc(lines, toolkit.CompareKeys)

	return lines, nil
}
