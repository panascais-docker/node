package main

import (
	"context"
	"fmt"

	"github.com/panascais-docker/toolkit"
	"github.com/spf13/cobra"
)

func publishCommand() *cobra.Command {
	var force bool

	command := &cobra.Command{
		Use:   "publish",
		Short: "Tag the pushed amd64 and arm64 digests of every built target as multi-platform images on GHCR",
		Args:  cobra.NoArgs,
		RunE:  func(command *cobra.Command, _ []string) error { return publish(command.Context(), force) },
	}
	command.Flags().BoolVar(&force, "force", false, "tag every image without checking the published fingerprints")

	return command
}

func mirrorCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "mirror",
		Short: "Copy the published images of every target from GHCR to Docker Hub and Quay by digest",
		Args:  cobra.NoArgs,
		RunE:  func(command *cobra.Command, _ []string) error { return mirror(command.Context()) },
	}
}

func publish(ctx context.Context, force bool) error {
	pushed, err := toolkit.ReadDigests(digestsDirectory)
	if err != nil {
		return err
	}

	pins, err := readPins()
	if err != nil {
		return err
	}

	publications, err := planManifests(pushed, pins)
	if err != nil {
		return err
	}

	if err := registries[0].Login(); err != nil {
		return err
	}

	return toolkit.Publish(ctx, registries[0], fingerprintAnnotation, publications, force)
}

func mirror(ctx context.Context) error {
	builds, err := plannedBuilds()
	if err != nil {
		return err
	}

	publications := make([]toolkit.Publication, len(builds))
	for index, build := range builds {
		publications[index] = toolkit.Publication{Names: build.names}
	}

	for _, registry := range registries {
		if err := registry.Login(); err != nil {
			return err
		}
	}

	return toolkit.Mirror(ctx, registries[0], registries[1:], publications)
}

func planManifests(pushed map[string]toolkit.Configuration, pins pins) ([]toolkit.Publication, error) {
	built := map[string]bool{}
	for _, architecture := range architectures {
		for key := range pushed[architecture] {
			built[key] = true
		}
	}

	if len(built) == 0 {
		return nil, fmt.Errorf("no pushed digests found in %s", digestsDirectory)
	}

	var publications []toolkit.Publication
	for _, key := range toolkit.SortedKeys(built) {
		line, variant, err := parseTarget(key)
		if err != nil {
			return nil, err
		}

		build, err := planBuild(line, variant, pins)
		if err != nil {
			return nil, err
		}

		var manifests []string
		for _, architecture := range architectures {
			digest := pushed[architecture][key]
			if digest == "" {
				return nil, fmt.Errorf("no pushed %s digest for %s", architecture, key)
			}

			manifests = append(manifests, digest)
		}

		publications = append(publications, toolkit.Publication{Fingerprint: build.fingerprint, Names: build.names, Manifests: manifests})
	}

	return publications, nil
}
