# Towonel agent for Home Assistant

A Home Assistant app repository with one app: the [Towonel](https://git.ow-ops.eu/towonel/towonel) agent. It makes Home Assistant reachable from the internet through your own server, without an open port at home.

To install it, read [the documentation](towonel_agent/DOCS.md).

## Development

The tests need Docker or Podman, `jq` and `openssl`. They start a Towonel server, the app and a fake Home Assistant.

```sh
docker build -t hass-towonel-agent:test towonel_agent
tests/run.sh hass-towonel-agent:test
```

With Podman, set `ENGINE=podman`. Home Assistant offers an update only if `version` in `towonel_agent/config.yaml` changes.
