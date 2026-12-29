# Towonel agent for Home Assistant

A Home Assistant app repository with one app: the [Towonel](https://git.ow-ops.eu/towonel/towonel) agent. It makes Home Assistant reachable from the internet through your own server, without an open port at home.

To install it, read [the documentation](towonel_agent/DOCS.md).

## Development

[mise](https://mise.jdx.dev) installs the tools and the Git hooks:

```sh
mise install
```

The unit tests need only Go. The end-to-end tests also need Docker or Podman with the command `docker`. They start a Towonel server, the image of the app and a fake Home Assistant.

```sh
go test ./...
docker buildx build --load -t hass-towonel-agent:test .
go test -tags e2e ./e2e
```

| Folder          | Content                                                      |
| --------------- | ------------------------------------------------------------ |
| `cmd/app`       | The program that starts Caddy and the agent in the container |
| `cmd/release`   | The program that publishes a version in CI                   |
| `e2e`           | The end-to-end tests                                         |
| `towonel_agent` | The configuration and documentation for Home Assistant       |

## Releases

[semVersie](https://github.com/RonaldPhilipsen/semVersie) calculates the version from the titles of the merged pull requests. CI then builds the image for amd64 and arm64, and moves the branch `stable` to a commit with the new version. Home Assistant reads that branch. The branch `main` always has version `0.0.0`.
