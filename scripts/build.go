package main

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/panascais-docker/toolkit"
	"github.com/spf13/cobra"
)

const digestsDirectory = "digests"

var (
	registries = []toolkit.Registry{
		{Host: "ghcr.io", Image: "ghcr.io/panascais-docker/node/node", Secrets: "CONTAINER", Parallelism: 4},
		{Image: "panascais/node", Secrets: "DOCKER", Parallelism: 2},
		{Host: "quay.io", Image: "quay.io/panascais/node", Secrets: "QUAY", Parallelism: 4},
	}
)

type build struct {
	line        string
	variant     variant
	version     string
	pnpm        string
	image       string
	builders    map[string]string
	names       []string
	fingerprint string
}

func buildCommand() *cobra.Command {
	var platform string

	command := &cobra.Command{
		Use:   "build <line>[-<variant>]",
		Short: "Build a line's variant (alpine by default), pushing by digest on GitHub Actions and loading and smoke testing locally",
		Args:  cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, arguments []string) error {
			return buildLine(command.Context(), arguments[0], platform)
		},
	}
	command.Flags().StringVar(&platform, "platform", "linux/"+runtime.GOARCH, "platform to build")

	return command
}

func buildLine(ctx context.Context, target, platform string) error {
	line, variant, err := parseTarget(target)
	if err != nil {
		return err
	}

	pins, err := readPins()
	if err != nil {
		return err
	}

	build, err := planBuild(line, variant, pins)
	if err != nil {
		return err
	}

	if os.Getenv("GITHUB_ACTIONS") == "true" {
		return push(ctx, build, platform)
	}

	return buildLocally(build, platform)
}

// parseTarget splits a <line>[-<variant>] target, defaulting to the first variant.
func parseTarget(target string) (string, variant, error) {
	line, name, found := strings.Cut(target, "-")
	if !found {
		return line, variants[0], nil
	}

	for _, variant := range variants {
		if variant.name == name {
			return line, variant, nil
		}
	}

	return "", variant{}, fmt.Errorf("unknown variant %q in %s", name, target)
}

func planBuild(line string, variant variant, pins pins) (build, error) {
	key := line + "-" + variant.name
	version, digest, pnpm := pins.versions[line], pins.digests[key], pins.pnpm[line]
	if !regexp.MustCompile(`^` + regexp.QuoteMeta(line) + `\.\d+\.\d+$`).MatchString(version) {
		return build{}, fmt.Errorf("invalid node version %q for line %s", version, line)
	}

	if !toolkit.DigestPattern.MatchString(digest) {
		return build{}, fmt.Errorf("invalid node digest %q for %s", digest, key)
	}

	if pnpm == "" {
		return build{}, fmt.Errorf("no pnpm version for line %s", line)
	}

	builders, err := builderImages(pins.builders, variant)
	if err != nil {
		return build{}, err
	}

	planned := build{
		line:     line,
		variant:  variant,
		version:  version,
		pnpm:     pnpm,
		image:    repository + ":" + version + "-" + variant.upstream + "@" + digest,
		builders: builders,
		names:    resolveNames(line, version, variant.name, pins.aliases),
	}

	planned.fingerprint, err = lineFingerprint(planned)

	return planned, err
}

// resolveNames lists the tags of a line's variant, canonical tag first. Every variant gets suffixed tags
// ("latest" becomes the bare variant name and latest-<variant>) and the default variant also owns the unsuffixed ones.
func resolveNames(line, version, variant string, aliases toolkit.Configuration) []string {
	minor, _, _ := strings.Cut(strings.TrimPrefix(version, line+"."), ".")

	bases := []string{line, line + "." + minor, version}
	for _, alias := range toolkit.SortedKeys(aliases) {
		if aliases[alias] == line {
			bases = append(bases, alias)
		}
	}

	var names []string
	if variant == variants[0].name {
		names = append(names, bases...)
	}

	for _, base := range bases {
		if base == "latest" {
			names = append(names, variant, "latest-"+variant)
		} else {
			names = append(names, base+"-"+variant)
		}
	}

	return names
}

// builderImages pins the base images of a variant as <NAME>_IMAGE build arguments.
func builderImages(builders toolkit.Configuration, variant variant) (map[string]string, error) {
	images := map[string]string{}
	for image, digest := range builders {
		name, _, found := strings.Cut(image, ":")
		if !found || !toolkit.DigestPattern.MatchString(digest) {
			return nil, fmt.Errorf("invalid builder %s@%s", image, digest)
		}

		if name == variant.name {
			images[strings.ToUpper(name)+"_IMAGE"] = library + image + "@" + digest
		}
	}

	return images, nil
}

func (build build) tags(registry toolkit.Registry) []string {
	tags := make([]string, len(build.names))
	for index, name := range build.names {
		tags[index] = registry.Image + ":" + name
	}

	return tags
}

func (build build) key() string {
	return build.line + "-" + build.variant.name
}

// source selects the variant's Dockerfile within the line's build context.
func (build build) source() []string {
	return []string{"--file", filepath.Join(build.line, "Dockerfile."+build.variant.name), build.line}
}

func (build build) arguments(revision string) []string {
	values := map[string]string{
		"BUILD_DATE":   time.Now().UTC().Format(time.RFC3339),
		"NODE_IMAGE":   build.image,
		"NODE_VERSION": build.version,
		"PNPM_VERSION": build.pnpm,
		"VCS_REF":      revision,
	}
	maps.Copy(values, build.builders)

	var arguments []string
	for _, key := range slices.Sorted(maps.Keys(values)) {
		arguments = append(arguments, "--build-arg", key+"="+values[key])
	}

	return arguments
}

func push(ctx context.Context, build build, platform string) error {
	revision, err := toolkit.Output("git", "rev-parse", "--short", "HEAD")
	if err != nil {
		return err
	}

	digest, err := toolkit.Push(ctx, toolkit.PushOptions{Registries: registries, Platform: platform, Arguments: build.arguments(revision), Source: build.source()})
	if err != nil {
		return err
	}

	_, architecture, _ := strings.Cut(platform, "/")

	return toolkit.WriteDigest(digestsDirectory, build.key(), architecture, digest)
}

func buildLocally(build build, platform string) error {
	builder, err := toolkit.Output("docker", "context", "show")
	if err != nil {
		return err
	}

	var tags []string
	for _, registry := range registries {
		for _, tag := range build.tags(registry) {
			tags = append(tags, "--tag", tag)
		}
	}

	arguments := slices.Concat(
		[]string{"buildx", "build", "--builder", builder, "--platform", platform, "--progress=plain", "--load"},
		tags,
		build.arguments("local"),
		build.source(),
	)
	if err := toolkit.Command("docker", arguments...).Run(); err != nil {
		return err
	}

	return verifyImage(build)
}

func verifyImage(build build) error {
	image := registries[0].Image + ":" + build.version + "-" + build.variant.name

	version, err := toolkit.Output("docker", "run", "--rm", image, "node", "--version")
	if err != nil {
		return err
	}

	if version != "v"+build.version {
		return fmt.Errorf("%s reports node %s, expected v%s", image, version, build.version)
	}

	return toolkit.Command("docker", "run", "--rm", image, "pnpm", "--version").Run()
}
