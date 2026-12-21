# Build from source

Bosun runs on **Intel/AMD** (`linux/amd64`) and **ARM** (`linux/arm64`) nodes.
Each [release](releases.md) ships the binary, the image and the chart for
both platforms. You can also build them yourself from the source repository.

## Requirements

- Git, GNU Make
- Go 1.27 or later, to build the binary
- Docker with Buildx, to build the container image

## Build the container image

=== "For this machine"

    ```sh
    make image
    ```

    The image is tagged `ghcr.io/flogfr/bosun:<version>`. To use another
    name, set `IMAGE`, for example `make image IMAGE=registry.example.com/bosun`.

=== "For amd64 and arm64"

    ```sh
    make images IMAGE=registry.example.com/bosun PUSH=1
    ```

    This command builds one multi-platform image and pushes it to your
    registry. Without `PUSH=1`, it only checks that both platforms build.

    If Docker answers *"Multi-platform build is not supported for the docker
    driver"*, create a Buildx builder once, then run the command again:

    ```sh
    docker buildx create --use
    ```

The image contains only the Bosun binary, on a minimal base image with no
shell. It is smaller than 40 MB on each platform and runs as the non-root
user `65532`.

## Build the binary

```sh
make build        # bin/bosun, for this machine
make build-all    # bin/bosun-linux-amd64 and bin/bosun-linux-arm64
```

## Package a release

```sh
make dist VERSION=v0.1.0
```

This command builds, in `dist/`, the same files as a published release: one
archive per platform, the Helm chart and `SHA256SUMS`, then checks them.

## Check the version

```console
$ bin/bosun --version
v0.1.0
$ docker run --rm ghcr.io/flogfr/bosun:v0.1.0 --version
v0.1.0
```

`bosun --help` lists the available options.
