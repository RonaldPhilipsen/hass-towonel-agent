# Towonel agent

This app connects Home Assistant to a Towonel server on the internet. Visitors connect to the server. The server sends their connections, still encrypted, to this app.

```text
visitor -> Towonel server -> agent -> Caddy -> Home Assistant
                             \__ this app __/
```

The app contains two programs. The agent opens the connection to the server, so your router needs no open port. Caddy decrypts the connection and gives Home Assistant the address of the visitor.

## Before you start

You need:

- A Towonel server, and a DNS record that points the hostname to it.
- A certificate for the hostname in `/ssl`, for example from the Let's Encrypt app.
- Home Assistant with HTTPS on port 443, with a valid certificate for the same hostname.

## Installation

1. On the Towonel server, create an invite for only this hostname:

   ```sh
   towonel invite create --name home-assistant --hostnames hass.example.com
   ```

2. Add these lines to `configuration.yaml`, or add the network to the list that you have:

   ```yaml
   http:
     use_x_forwarded_for: true
     trusted_proxies:
       - 172.30.33.0/24
   ```

3. Restart Home Assistant.
4. In the app store, add the repository `https://github.com/RonaldPhilipsen/hass-towonel-agent#stable`. The part `#stable` is necessary, because the branch `main` has no version.
5. Install the app.
6. Fill in the configuration, and turn on "Watchdog".
7. Start the app.

The log shows `Started for hass.example.com`. If Home Assistant answers with `400: Bad Request`, step 2 is not correct.

## Configuration

| Option                | Meaning                                                                                                                                            |
| --------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------- |
| `invite_token`        | The token from step 1. Keep it secret.                                                                                                             |
| `hostname`            | The public name of Home Assistant.                                                                                                                 |
| `trusted_edges`       | The public keys of your Towonel servers. The app connects to no other server. If the list is empty, the app trusts each server that the hub gives. |
| `certfile`, `keyfile` | The certificate and its private key in `/ssl`.                                                                                                     |
| `log_level`           | `trace`, `debug`, `info`, `warn` or `error`.                                                                                                       |

To find the public key of a server, open `https://<hub>/v1/health` and copy `node_id`.

## Certificate renewal

The app looks at the certificate files each minute. If they change, Caddy uses the new certificate without a restart. Open connections, such as the Home Assistant frontend, close and connect again. If the certificate and the key do not belong together, Caddy keeps the old certificate.

## Use with a second agent

Another agent can serve a wildcard such as `*.example.com` on the same server. Towonel prefers the exact name, so visitors for `hass.example.com` go to this app. If the app stops, they go to the agent with the wildcard. Give each agent its own invite.

## Security

- The app has no access to the Home Assistant API, the Supervisor API, Docker or the host network.
- The image contains no operating system and no shell.
- Each program runs as its own normal user without privileges. Caddy cannot read the invite token, and the agent cannot read the private key.
- The private key stays in memory. `/ssl` is read-only for the app.
