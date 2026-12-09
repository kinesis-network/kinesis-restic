#!/bin/sh
# Builds the image for each platform, saves it as an archive that
# `docker load` reads, and runs the tests inside the image the archive
# gives.
#
# The archive names no tag: a load gives the image's id, and a node knows
# the image by that. A tag in the archive would go onto the node's Docker
# with it, in place of whatever image had that name there.
#
# The workflow runs this. So can a person, with Docker, buildx with a builder
# of the docker-container kind (`docker buildx create --use`), and QEMU for
# a platform that is not the machine's own.
#
# Usage: ./build.sh [arch ...]    arch: amd64, arm64. Default: both.
set -eu
[ $# -gt 0 ] || set -- amd64 arm64
for arch in "$@"; do
	name="kinesis-restic-$arch"
	docker buildx build --platform "linux/$arch" \
		--output "type=docker,dest=$name.tar" .
	# gzip: every Docker loads it as it is.
	gzip -9 -n -f "$name.tar"

	# The tests once more, inside the image as the archive gives it: its
	# own scripts at /ksv, each run by its first line, with its own tools.
	# Where there is no Go, a test binary built elsewhere is run.
	image="$(docker load -i "$name.tar.gz" |
		sed -n 's/^Loaded image\( ID\)\{0,1\}: //p' | head -n 1)"
	[ -n "$image" ] || { echo "the load named no image" >&2; exit 1; }
	if command -v go > /dev/null; then
		CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go test -c -o "helper-$arch.test" .
	fi
	docker run --rm --platform "linux/$arch" -v "$PWD:/src:ro" \
		-e HELPER_SCRIPTS=/ksv --entrypoint "/src/helper-$arch.test" \
		"$image" -test.v
	docker run --rm --platform "linux/$arch" "$image" version
done
ls -l kinesis-restic-*.tar.gz
