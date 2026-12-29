# Towonel agent for Home Assistant

A Home Assistant app repository with one app: the [Towonel](https://git.ow-ops.eu/towonel/towonel) agent. It makes Home Assistant reachable from the internet through your own server, without an open port at home.

## Installation

Home Assistant OS or Supervised is necessary, on aarch64 or amd64. You also need your own Towonel server.

Click this button to add the repository to your Home Assistant, and then install the app "Towonel agent":

[![Add the repository to Home Assistant](https://my.home-assistant.io/badges/supervisor_add_addon_repository.svg)](https://my.home-assistant.io/redirect/supervisor_add_addon_repository/?repository_url=https%3A%2F%2Fgithub.com%2FRonaldPhilipsen%2Fhass-towonel-agent)

Or add the address by hand: go to Settings, Apps, App store, open the menu, select "Repositories", and add `https://github.com/RonaldPhilipsen/hass-towonel-agent`.

[The documentation](towonel_agent/DOCS.md) gives the full steps and the configuration.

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

[semVersie](https://github.com/RonaldPhilipsen/semVersie) calculates the version from the titles of the merged pull requests. CI then builds the image for amd64 and arm64, and moves the branch `stable` to a commit with the new version. Home Assistant reads that branch, because it is the default branch on GitHub. The branch `main` always has version `0.0.0`, and it has no image.
